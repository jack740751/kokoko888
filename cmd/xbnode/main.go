// xbnode: self-developed Xboard node backend (AnyTLS + VMess).
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/xbnode/xbnode/internal/cert"
	"github.com/xbnode/xbnode/internal/config"
	"github.com/xbnode/xbnode/internal/core"
	"github.com/xbnode/xbnode/internal/panel"
	"github.com/xbnode/xbnode/internal/sysstat"
	"github.com/xbnode/xbnode/internal/traffic"
)

// version is the xbnode release version. Bump on every release
// (patch for fixes, minor for features) and keep in sync with
// SCRIPT_VERSION in xbnode.sh.
const version = "1.3.1"

type app struct {
	cfg     *config.Config
	log     *slog.Logger
	panel   *panel.Client
	core    *core.Manager
	tracker *traffic.Tracker
	stats   *sysstat.Collector

	mu          sync.Mutex
	lastConfig  *panel.NodeConfig
	lastUsers   []panel.User
	appliedHash string
}

func main() {
	configPath := flag.String("config", "/etc/xbnode/config.json", "path to config file")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("xbnode v" + version)
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "xbnode: %v\n", err)
		os.Exit(1)
	}

	var level slog.Level
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		logger.Error("create data dir", "err", err)
		os.Exit(1)
	}

	a := &app{
		cfg:     cfg,
		log:     logger,
		panel:   panel.NewClient(cfg.PanelURL, cfg.Token, cfg.NodeID, cfg.NodeType),
		core:    &core.Manager{},
		tracker: traffic.NewTracker(cfg.DataDir),
		stats:   &sysstat.Collector{},
	}
	if err := a.tracker.Load(); err != nil {
		logger.Error("load traffic state", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	logger.Info("xbnode starting", "version", version, "panel", cfg.PanelURL, "node_id", cfg.NodeID, "node_type", cfg.NodeType)

	// Initial sync: keep retrying until the panel answers once.
	for {
		if err := a.syncOnce(ctx, true); err != nil {
			logger.Warn("initial sync failed, retrying", "err", err)
			select {
			case <-ctx.Done():
				logger.Info("shutdown during initial sync")
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		break
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); a.syncLoop(ctx) }()
	go func() { defer wg.Done(); a.pushLoop(ctx) }()

	<-ctx.Done()
	logger.Info("shutting down, final push attempt")
	pushCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	a.pushOnce(pushCtx)
	cancel()
	a.core.Stop()
	if err := a.tracker.Save(); err != nil {
		logger.Warn("save traffic state", "err", err)
	}
	wg.Wait()
	logger.Info("xbnode stopped")
}

func (a *app) pullInterval() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastConfig != nil && a.lastConfig.BaseConfig.PullInterval > 0 {
		return time.Duration(a.lastConfig.BaseConfig.PullInterval) * time.Second
	}
	return 60 * time.Second
}

func (a *app) pushInterval() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastConfig != nil && a.lastConfig.BaseConfig.PushInterval > 0 {
		return time.Duration(a.lastConfig.BaseConfig.PushInterval) * time.Second
	}
	return 45 * time.Second
}

func (a *app) syncLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.pullInterval()):
			if err := a.syncOnce(ctx, false); err != nil && !errors.Is(err, context.Canceled) {
				a.log.Warn("sync failed", "err", err)
			}
		}
	}
}

func (a *app) pushLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.pushInterval()):
			a.pushOnce(ctx)
		}
	}
}

// syncOnce fetches config+users and (re)starts the core when they changed.
func (a *app) syncOnce(ctx context.Context, initial bool) error {
	cfgChanged := false
	newCfg, err := a.panel.FetchConfig(ctx)
	switch {
	case err == nil:
		a.mu.Lock()
		a.lastConfig = newCfg
		a.mu.Unlock()
		cfgChanged = true
	case errors.Is(err, panel.ErrNotModified):
		// keep lastConfig
	default:
		return err
	}

	usersChanged := false
	users, err := a.panel.FetchUsers(ctx)
	switch {
	case err == nil:
		a.mu.Lock()
		a.lastUsers = users
		a.mu.Unlock()
		usersChanged = true
	case errors.Is(err, panel.ErrNotModified):
	default:
		return err
	}

	a.mu.Lock()
	lastCfg, lastUsers := a.lastConfig, a.lastUsers
	a.mu.Unlock()
	if lastCfg == nil {
		return errors.New("no node config yet")
	}
	if !initial && !cfgChanged && !usersChanged {
		return nil
	}

	hash := stateHash(lastCfg, lastUsers)
	a.mu.Lock()
	same := hash == a.appliedHash
	a.mu.Unlock()
	if same && a.core.Running() {
		return nil
	}

	a.log.Info("panel config/users changed, rebuilding core",
		"users", len(lastUsers), "port", a.effectivePort(lastCfg))

	// Preserve traffic counters across the restart.
	if a.core.Running() {
		if counters, err := a.core.ReadCounters(ctx); err == nil {
			a.tracker.Observe(counters)
		} else {
			a.log.Warn("read counters before restart", "err", err)
		}
		a.tracker.OnBoxRestart()
		a.core.Stop()
	}

	protocol := lastCfg.Protocol
	if protocol == "" {
		protocol = a.cfg.NodeType
	}
	tlsEnabled := protocol != "vmess" || lastCfg.TLS == 1
	serverName := lastCfg.ServerName
	if serverName == "" {
		serverName = lastCfg.TLSSettings.ServerName
	}
	var certPath, keyPath string
	var acme *core.ACMEParams
	if tlsEnabled {
		var err error
		certPath, keyPath, acme, err = a.resolveCert(lastCfg, serverName)
		if err != nil {
			return err
		}
	}
	echKey := ""
	if lastCfg.TLSSettings.ECH != nil && lastCfg.TLSSettings.ECH.Enabled {
		echKey = lastCfg.TLSSettings.ECH.Key
	}
	// AnyTLS runs behind an SNI gate on the public port so browsers
	// and scanners get a reset instead of the self-signed cert (Soga
	// behaviour). The sing-box inbound moves to a loopback port.
	gated := (protocol == "" || protocol == "anytls") && serverName != ""
	listenIP, listenPort := lastCfg.ListenIP, a.effectivePort(lastCfg)
	internalPort := 0
	if gated {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		internalPort = ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		listenIP, listenPort = "127.0.0.1", internalPort
	}
	configJSON, err := core.BuildConfig(core.Params{
		Protocol:        protocol,
		ListenIP:        listenIP,
		Port:            listenPort,
		ServerName:      serverName,
		PaddingScheme:   lastCfg.PaddingScheme,
		CertPath:        certPath,
		KeyPath:         keyPath,
		Users:           lastUsers,
		Network:         lastCfg.Network,
		NetworkSettings: lastCfg.NetworkSettings,
		TLSEnabled:      tlsEnabled,
		ECHKey:          echKey,
		Multiplex:       lastCfg.Multiplex,
		ACME:            acme,
		V2RayAPIListen:  a.cfg.V2RayAPIListen,
		ClashAPIListen:  a.cfg.ClashAPIListen,
		ClashAPISecret:  a.cfg.ClashAPISecret,
		LogLevel:        a.cfg.LogLevel,
		AliveTracking:   a.cfg.AliveTracking,
	})
	if err != nil {
		return err
	}
	if err := a.core.Start(configJSON, a.cfg.V2RayAPIListen); err != nil {
		return err
	}
	if gated {
		publicIP := lastCfg.ListenIP
		if publicIP == "" {
			publicIP = "0.0.0.0"
		}
		if err := a.core.StartGate(
			net.JoinHostPort(publicIP, fmt.Sprint(a.effectivePort(lastCfg))),
			net.JoinHostPort("127.0.0.1", fmt.Sprint(internalPort)),
			serverName,
		); err != nil {
			a.core.Stop()
			return err
		}
	}
	a.mu.Lock()
	a.appliedHash = hash
	a.mu.Unlock()
	a.log.Info("core started", "users", len(lastUsers), "port", a.effectivePort(lastCfg))
	return nil
}

func (a *app) effectivePort(cfg *panel.NodeConfig) int {
	if a.cfg.ListenPortOverride > 0 {
		return a.cfg.ListenPortOverride
	}
	return cfg.ServerPort
}

// resolveCert decides how the TLS certificate is provided.
//
// Mode resolution: local config cert_mode wins, then panel
// cert_config.cert_mode, default "self".
//   - self: self-signed cert in the data dir (existing behavior)
//   - http/acme: sing-box ACME HTTP-01/TLS-ALPN auto cert
//   - dns: sing-box ACME DNS-01 (panel dns_provider + dns_env)
//   - file: PEM content from panel cert_config written to data dir
//   - none: no cert material (only valid when TLS is off)
//
// ACME account/certs persist in <data_dir>/acme so restarts reuse them.
func (a *app) resolveCert(cfg *panel.NodeConfig, serverName string) (string, string, *core.ACMEParams, error) {
	domain := serverName
	mode := "self"
	email := a.cfg.CertEmail
	var dnsProvider string
	var dnsEnv map[string]string
	if cfg.CertConfig != nil {
		if cfg.CertConfig.Domain != "" {
			domain = cfg.CertConfig.Domain
		}
		if cfg.CertConfig.CertMode != "" {
			mode = cfg.CertConfig.CertMode
		}
		if email == "" {
			email = cfg.CertConfig.Email
		}
		dnsProvider = cfg.CertConfig.DNSProvider
		dnsEnv = cfg.CertConfig.DNSEnv
	}
	if a.cfg.CertMode != "" {
		mode = a.cfg.CertMode
	}
	if a.cfg.CertDomain != "" {
		domain = a.cfg.CertDomain
	}
	switch mode {
	case "self", "":
		certPath, keyPath, err := cert.Ensure(a.cfg.DataDir, domain)
		return certPath, keyPath, nil, err
	case "http", "acme", "dns":
		if domain == "" {
			return "", "", nil, errors.New("acme: domain is required (set cert_domain or panel cert_config.domain)")
		}
		acme := &core.ACMEParams{
			Domain:  domain,
			Email:   email,
			DataDir: filepath.Join(a.cfg.DataDir, "acme"),
		}
		if mode == "dns" {
			acme.DNSProvider = dnsProvider
			acme.DNSEnv = dnsEnv
		}
		a.log.Info("using ACME auto certificate", "mode", mode, "domain", domain)
		return "", "", acme, nil
	case "file":
		if cfg.CertConfig == nil || cfg.CertConfig.CertContent == "" || cfg.CertConfig.KeyContent == "" {
			return "", "", nil, errors.New("cert_mode file: panel cert_config missing cert_content/key_content")
		}
		certPath, keyPath := cert.Paths(a.cfg.DataDir)
		if err := os.MkdirAll(a.cfg.DataDir, 0o700); err != nil {
			return "", "", nil, err
		}
		if err := os.WriteFile(certPath, []byte(cfg.CertConfig.CertContent), 0o644); err != nil {
			return "", "", nil, err
		}
		if err := os.WriteFile(keyPath, []byte(cfg.CertConfig.KeyContent), 0o600); err != nil {
			return "", "", nil, err
		}
		return certPath, keyPath, nil, nil
	case "none":
		return "", "", nil, errors.New("cert_mode none but TLS is enabled")
	default:
		return "", "", nil, fmt.Errorf("unsupported cert_mode %q", mode)
	}
}

// pushOnce runs one traffic/alive/status reporting cycle.
func (a *app) pushOnce(ctx context.Context) {
	if counters, err := a.core.ReadCounters(ctx); err == nil {
		a.tracker.Observe(counters)
	} else {
		a.log.Warn("read counters", "err", err)
	}

	deltas, snapshot := a.tracker.Pending()
	if len(deltas) > 0 {
		payload := make(map[string][2]int64, len(deltas))
		for k, v := range deltas {
			payload[k] = v
		}
		if err := a.panel.PushTraffic(ctx, payload); err != nil {
			a.log.Warn("push traffic failed, will retry", "err", err, "users", len(payload))
		} else {
			a.tracker.MarkPushed(snapshot)
			a.log.Debug("pushed traffic", "users", len(payload))
		}
	}
	if err := a.tracker.Save(); err != nil {
		a.log.Warn("save traffic state", "err", err)
	}

	if a.cfg.AliveTracking {
		alive := a.core.Alive()
		if err := a.panel.PushAlive(ctx, alive); err != nil {
			a.log.Warn("push alive failed", "err", err)
		}

		if list, err := a.panel.FetchAliveList(ctx); err == nil {
			a.log.Debug("alivelist fetched", "users", len(list))
		} else {
			a.log.Warn("fetch alivelist failed", "err", err)
		}
	}

	st := a.stats.Collect()
	err := a.panel.PushStatus(ctx, panel.StatusPayload{
		CPU:  st.CPU,
		Mem:  panel.MemStat{Total: st.MemTotal, Used: st.MemUsed},
		Swap: panel.MemStat{Total: st.SwapTotal, Used: st.SwapUsed},
		Disk: panel.MemStat{Total: st.DiskTotal, Used: st.DiskUsed},
	})
	if err != nil {
		a.log.Warn("push status failed", "err", err)
	}
}

func stateHash(cfg *panel.NodeConfig, users []panel.User) string {
	h := sha256.New()
	h.Write(cfg.Raw)
	ub, _ := json.Marshal(users)
	h.Write(ub)
	return hex.EncodeToString(h.Sum(nil))
}
