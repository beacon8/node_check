package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nodecheck/internal/agent"
	"nodecheck/internal/probe"
)

var version = "0.3.0"

func main() {
	if err := run(); err != nil {
		slog.Error("启动失败", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		listen             = flag.String("listen", envOr("AGENT_LISTEN", "127.0.0.1:8787"), "API 监听地址")
		agentID            = flag.String("agent-id", envOr("AGENT_ID", ""), "Agent 稳定标识，如 hk-2")
		token              = flag.String("token", envOr("AGENT_TOKEN", ""), "Bearer 访问凭据（只由业务后端持有）")
		dbPath             = flag.String("db", envOr("AGENT_DB", "data/agent.db"), "SQLite 文件路径")
		testURL            = flag.String("test-url", envOr("AGENT_TEST_URL", probe.DefaultTestURL), "代理检测访问的测试网址")
		tcpTimeout         = flag.Duration("tcp-timeout", envDuration("AGENT_TCP_TIMEOUT", probe.DefaultTCPTimeout), "单节点 TCP 检测超时")
		proxyTimeout       = flag.Duration("proxy-timeout", envDuration("AGENT_PROXY_TIMEOUT", probe.DefaultProxyTimeout), "单节点代理检测超时")
		dnsServer          = flag.String("dns", envOr("AGENT_DNS", probe.DefaultDNSServer), "解析节点入口域名使用的 DNS 服务器")
		samples            = flag.Int("samples", envInt("AGENT_SAMPLES", probe.DefaultSamples), "每个节点延迟采样次数，取最低值")
		allowPrivate       = flag.Bool("allow-private-targets", envBool("AGENT_ALLOW_PRIVATE_TARGETS", false), "仅受控测试：允许拨号私网/回环目标（生产禁止）")
		defaultConcurrency = flag.Int("default-concurrency", envInt("AGENT_DEFAULT_CONCURRENCY", agent.DefaultConcurrency), "默认节点并发数")
		maxConcurrency     = flag.Int("max-concurrency", envInt("AGENT_MAX_CONCURRENCY", agent.DefaultMaxConcurrency), "允许的最大节点并发数")
		maxActiveJobs      = flag.Int("max-active-jobs", envInt("AGENT_MAX_ACTIVE_JOBS", agent.DefaultMaxActiveJobs), "同时执行的任务数，其余排队")
		maxNodes           = flag.Int("max-nodes", envInt("AGENT_MAX_NODES", agent.DefaultMaxNodes), "单次任务最大节点数")
		logLevel           = flag.String("log-level", envOr("AGENT_LOG_LEVEL", "info"), "日志级别: debug/info/warn/error")
		printVersion       = flag.Bool("version", false, "打印版本号后退出")
	)
	flag.Parse()

	if *printVersion {
		fmt.Println(version)
		return nil
	}
	if *agentID == "" {
		return fmt.Errorf("必须设置 -agent-id 或 AGENT_ID（稳定标识，如 hk-2）")
	}
	if *token == "" {
		return fmt.Errorf("必须设置 -token 或 AGENT_TOKEN")
	}
	level := slog.LevelInfo
	switch *logLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	checker, err := probe.NewWithOptions(probe.Options{
		TestURL:             *testURL,
		TCPTimeout:          *tcpTimeout,
		ProxyTimeout:        *proxyTimeout,
		DNSServer:           *dnsServer,
		Samples:             *samples,
		AllowPrivateTargets: *allowPrivate,
	})
	if err != nil {
		return err
	}
	store, err := agent.OpenStore(*dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	if reconciled, err := store.ReconcileInterrupted(time.Now().UTC()); err != nil {
		return fmt.Errorf("处理中断任务失败: %w", err)
	} else if reconciled > 0 {
		logger.Warn("已处理上次未完成任务", "count", reconciled)
	}

	manager, err := agent.NewManager(store, agent.ManagerOptions{
		AgentID:            *agentID,
		DefaultConcurrency: *defaultConcurrency,
		MaxConcurrency:     *maxConcurrency,
		MaxActiveJobs:      *maxActiveJobs,
		MaxNodesPerJob:     *maxNodes,
		Checker:            checker,
		Logger:             logger,
	})
	if err != nil {
		return err
	}
	defer manager.Close()

	server, err := agent.NewServer(manager, *token, version, logger)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logger.Info("配置加载完成",
		"agent_id", *agentID,
		"db", *dbPath,
		"test_url", *testURL,
		"tcp_timeout", tcpTimeout.String(),
		"proxy_timeout", proxyTimeout.String(),
		"dns", *dnsServer,
		"samples", *samples,
		"default_concurrency", *defaultConcurrency,
		"max_concurrency", *maxConcurrency,
		"max_active_jobs", *maxActiveJobs,
		"allow_private_targets", *allowPrivate,
	)
	return server.Serve(ctx, *listen)
}

func envOr(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envBool(key string, fallback bool) bool {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envDuration(key string, fallback time.Duration) time.Duration {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return fallback
	}
	return parsed
}
