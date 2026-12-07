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

	"nodecheck/internal/bizdemo"
)

var version = "0.2.0"

func main() {
	if err := run(); err != nil {
		slog.Error("启动失败", "error", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", envOr("BIZ_LISTEN", "127.0.0.1:8790"), "API 监听地址")
	dbPath := flag.String("db", envOr("BIZ_DB", "data/biz.db"), "SQLite 文件路径")
	webDir := flag.String("web", envOr("BIZ_WEB", "web/dist"), "前端构建产物目录（为空则仅提供 API）")
	releaseDir := flag.String("release-dir", envOr("BIZ_RELEASE_DIR", "dist/release"), "安装命令使用的本地发行目录（含 v<version>/install.sh）")
	installBaseURL := flag.String("install-base-url", envOr("BIZ_INSTALL_BASE_URL", ""), "固定版本的发行地址（如 GitHub Release v0.2.0 下载目录）；为空时尝试用本机 /downloads")
	installListen := flag.String("install-listen", envOr("BIZ_INSTALL_LISTEN", "127.0.0.1:8787"), "安装命令写入的 Agent 默认监听地址")
	partnerDefaultConcurrency := flag.Int("partner-default-concurrency", envInt("BIZ_PARTNER_DEFAULT_CONCURRENCY", bizdemo.DefaultPartnerConcurrency), "第三方检查默认总节点并发数")
	partnerMaxConcurrency := flag.Int("partner-max-concurrency", envInt("BIZ_PARTNER_MAX_CONCURRENCY", bizdemo.DefaultPartnerMaxConcurrency), "第三方检查允许的最大总节点并发数")
	partnerMaxNodes := flag.Int("partner-max-nodes", envInt("BIZ_PARTNER_MAX_NODES", bizdemo.DefaultPartnerMaxNodes), "第三方检查单次最大节点数")
	partnerPerAgentLimit := flag.Int("partner-per-agent-nodes", envInt("BIZ_PARTNER_PER_AGENT_NODES", bizdemo.DefaultPartnerPerAgentLimit), "单个 Agent 同时在途节点上限")
	partnerHealthInterval := flag.Duration("partner-health-interval", envDuration("BIZ_PARTNER_HEALTH_INTERVAL", 30*time.Second), "Agent 周期健康/能力校验间隔")
	partnerPollInterval := flag.Duration("partner-poll-interval", envDuration("BIZ_PARTNER_POLL_INTERVAL", bizdemo.DefaultPartnerPollInterval), "子任务状态轮询间隔")
	partnerChildTimeout := flag.Duration("partner-child-timeout", envDuration("BIZ_PARTNER_CHILD_TIMEOUT", bizdemo.DefaultPartnerChildTimeout), "子任务有界等待时间，超时标记失联且不重复派发")
	partnerAllowPrivate := flag.Bool("partner-allow-private-targets", envBool("BIZ_PARTNER_ALLOW_PRIVATE_TARGETS", false), "仅受控测试：允许第三方检查预校验私网/回环目标")
	partnerAllowUnsafe := flag.Bool("partner-allow-unsafe-test-agents", envBool("BIZ_PARTNER_ALLOW_UNSAFE_TEST_AGENTS", false), "仅受控测试：允许 dial_guard=false 的 Agent 进入第三方池；生产禁止")
	logLevel := flag.String("log-level", envOr("BIZ_LOG_LEVEL", "info"), "日志级别")
	flag.Parse()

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

	store, err := bizdemo.OpenStore(*dbPath)
	if err != nil {
		return fmt.Errorf("打开数据库失败: %w", err)
	}
	defer store.Close()
	if err = store.SeedDemoUsers(); err != nil {
		return fmt.Errorf("初始化演示用户失败: %w", err)
	}

	server, err := bizdemo.NewServer(store, bizdemo.NewAgentClient(), version, logger)
	if err != nil {
		return err
	}
	server.SetWebDir(*webDir)
	server.SetInstaller(*releaseDir, *installBaseURL, *installListen, version)
	engine := bizdemo.NewPartnerEngine(store, bizdemo.NewAgentClient(), logger, bizdemo.PartnerEngineOptions{
		DefaultConcurrency:    *partnerDefaultConcurrency,
		MaxConcurrency:        *partnerMaxConcurrency,
		MaxNodesPerCheck:      *partnerMaxNodes,
		PerAgentNodeLimit:     *partnerPerAgentLimit,
		ChildTimeout:          *partnerChildTimeout,
		PollInterval:          *partnerPollInterval,
		AllowPrivateTargets:   *partnerAllowPrivate,
		AllowUnsafeTestAgents: *partnerAllowUnsafe,
	})
	defer engine.Close()
	if reconciled, reconcileErr := engine.Reconcile(time.Now().UTC()); reconcileErr != nil {
		return fmt.Errorf("处理第三方检查遗留任务失败: %w", reconcileErr)
	} else if reconciled > 0 {
		logger.Warn("已中断上次遗留的第三方检查", "count", reconciled)
	}
	server.SetPartnerEngine(engine)
	if *webDir != "" {
		if info, statErr := os.Stat(*webDir); statErr != nil || !info.IsDir() {
			logger.Warn("前端目录不存在，仅提供 API；请先在 web/ 执行 npm install && npm run build", "web", *webDir)
		} else {
			logger.Info("前端页面已挂载", "url", "http://"+*listen, "web", *webDir)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	server.StartHealthMonitor(ctx, *partnerHealthInterval)
	logger.Info("演示用户", "users", []string{"u_alice", "u_bob", "admin"}, "认证方式", "X-User-Id 请求头（仅示例）")
	logger.Info("第三方 API 配置", "default_concurrency", *partnerDefaultConcurrency, "max_concurrency", *partnerMaxConcurrency, "per_agent_nodes", *partnerPerAgentLimit, "health_interval", partnerHealthInterval.String(), "child_timeout", partnerChildTimeout.String())
	logger.Info("Agent 安装发行配置", "version", version, "release_dir", *releaseDir, "install_base_url", *installBaseURL, "install_listen", *installListen)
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
