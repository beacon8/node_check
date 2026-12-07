package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"nodecheck/internal/bizdemo"
)

var version = "0.3.0"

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
	installBaseURL := flag.String("install-base-url", envOr("BIZ_INSTALL_BASE_URL", ""), "固定版本的发行地址（如 GitHub Release v0.3.0 下载目录）；为空时尝试用本机 /downloads")
	installListen := flag.String("install-listen", envOr("BIZ_INSTALL_LISTEN", "127.0.0.1:8787"), "安装命令写入的 Agent 默认监听地址")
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
	if *webDir != "" {
		if info, statErr := os.Stat(*webDir); statErr != nil || !info.IsDir() {
			logger.Warn("前端目录不存在，仅提供 API；请先在 web/ 执行 npm install && npm run build", "web", *webDir)
		} else {
			logger.Info("前端页面已挂载", "url", "http://"+*listen, "web", *webDir)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logger.Info("演示用户", "users", []string{"u_alice", "u_bob", "admin"}, "认证方式", "X-User-Id 请求头（仅示例）")
	logger.Info("Agent 安装发行配置", "version", version, "release_dir", *releaseDir, "install_base_url", *installBaseURL, "install_listen", *installListen)
	return server.Serve(ctx, *listen)
}

func envOr(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}
