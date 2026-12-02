package main

import (
	"context"
	"log"

	"njk_go/internal/client/ai"
	"njk_go/internal/client/bbh"
	"njk_go/internal/client/imagegen"
	"njk_go/internal/client/pgstore"
	"njk_go/internal/config"
	"njk_go/internal/service"
	"njk_go/internal/transport/ws"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("配置加载失败: %v", err)
		return
	}

	store, err := pgstore.InitStore(cfg.DSN())
	if err != nil {
		log.Fatalf("数据库连接失败: %v", err)
		return
	}

	botService := service.NewService(
		cfg,
		store,
		ai.NewClient(cfg.BaseURL, cfg.APIKey, cfg.ModelName),
		ai.NewClient(cfg.FreeModelBaseURL, cfg.FreeModelAPIKey, cfg.FreeModelName),
		imagegen.NewClient(cfg.ImageGenBaseURL, cfg.ImageGenAPIKey, cfg.ImageGenModelName),
		bbh.NewClient(cfg.BBHBaseURL),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	botService.StartGroupContextScheduler(ctx)

	server := ws.NewServer(cfg.ListenAddr, botService)
	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("WebSocket 服务启动失败: %v", err)
		return
	}
}
