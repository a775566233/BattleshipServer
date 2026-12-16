package main

import (
	"embed"
	"fmt"
	"log"
	"net/http"

	"BattleshipServer/internal/api"
	"BattleshipServer/internal/config"
	"BattleshipServer/internal/db"
	"BattleshipServer/internal/room"
)

//go:embed internal/admin/admin.html
var adminFS embed.FS

func main() {
	cfg, err := config.Load("config.json")
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	store, err := db.Open(cfg.DBDriver, cfg.DBDsn)
	if err != nil {
		log.Fatalf("连接数据库 (%s) 失败: %v", cfg.DBDriver, err)
	}
	defer store.SQL.Close()

	if err := store.SeedDefaults(cfg.DefaultAdminUser, cfg.DefaultAdminPass, cfg.DefaultMaxSlots); err != nil {
		log.Fatalf("初始化默认数据失败: %v", err)
	}

	roomMgr := room.NewManager()
	srv := api.NewServer(cfg, store, roomMgr, adminFS)

	addr := fmt.Sprintf(":%d", cfg.Port)
	log.Printf("====================================================")
	log.Printf("⚓ BattleshipServer 启动成功！")
	log.Printf("   数据库引擎 : %s", store.Driver)
	log.Printf("   API 地址   : http://localhost:%d/api/health", cfg.Port)
	log.Printf("   管理后台   : http://localhost:%d/admin  (默认账号 %s / %s)", cfg.Port, cfg.DefaultAdminUser, cfg.DefaultAdminPass)
	log.Printf("====================================================")

	if err := http.ListenAndServe(addr, srv.Routes()); err != nil {
		log.Fatalf("HTTP 服务启动失败: %v", err)
	}
}
