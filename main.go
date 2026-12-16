package main

import (
	"embed"
	"fmt"
	"log"
	"net/http"
	"strconv"

	"BattleshipServer/internal/api"
	"BattleshipServer/internal/config"
	"BattleshipServer/internal/db"
	"BattleshipServer/internal/logger"
	"BattleshipServer/internal/room"
)

//go:embed internal/admin/admin.html
var adminFS embed.FS

func main() {
	const cfgPath = "config.json"

	if err := logger.InitFile("./data/server.log"); err != nil {
		log.Printf("⚠ 无法打开日志文件 ./data/server.log: %v（仅输出到控制台与内存日志）", err)
	}

	cfg, err := config.Load(cfgPath)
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

	// Startup two-way sync: synchronize config.json (plus env overrides) into DB so editing config.json
	// and restarting always takes effect, while Web Admin edits write back to config.json immediately.
	if err := store.SetEmailConfig(cfg.Email); err != nil {
		logger.Warn("system", "启动同步邮箱配置到数据库失败", err.Error())
	}
	if err := store.SetSetting("default_max_slots", strconv.Itoa(cfg.DefaultMaxSlots)); err != nil {
		logger.Warn("system", "启动同步默认栏位上限到数据库失败", err.Error())
	}

	roomMgr := room.NewManager()
	srv := api.NewServer(cfg, cfgPath, store, roomMgr, adminFS)

	addr := fmt.Sprintf(":%d", cfg.Port)
	smtpSummary := "开发演示模式（未启用真实 SMTP）"
	if cfg.Email.Enabled && cfg.Email.SMTPHost != "" {
		mode := "STARTTLS"
		if cfg.Email.UseSSL {
			mode = "SSL/TLS"
		}
		smtpSummary = fmt.Sprintf("已启用 (%s:%d · %s · %s)", cfg.Email.SMTPHost, cfg.Email.SMTPPort, mode, cfg.Email.SMTPUser)
	}
	logger.Info("system",
		fmt.Sprintf("BattleshipServer 启动成功 | DB=%s | Port=%d | SMTP=%s", store.Driver, cfg.Port, smtpSummary),
		fmt.Sprintf("配置文件: %s\n日志文件: ./data/server.log\n管理后台: http://localhost:%d/admin", cfgPath, cfg.Port),
	)

	log.Printf("====================================================")
	log.Printf("⚓ 舰队对决 BattleshipServer 启动成功！")
	log.Printf("   数据库引擎 : %s", store.Driver)
	log.Printf("   SMTP 状态  : %s", smtpSummary)
	log.Printf("   API 地址   : http://localhost:%d/api/health", cfg.Port)
	log.Printf("   管理后台   : http://localhost:%d/admin  (默认账号 %s / %s)", cfg.Port, cfg.DefaultAdminUser, cfg.DefaultAdminPass)
	log.Printf("   日志文件   : ./data/server.log")
	log.Printf("====================================================")

	if err := http.ListenAndServe(addr, srv.Routes()); err != nil {
		log.Fatalf("HTTP 服务启动失败: %v", err)
	}
}
