# BattleshipServer (Go 后端服务)

3D 历史海战模拟器的配套后端服务器，支持：
- **多数据库**：SQLite（默认零配置，纯 Go 无 CGO）、MySQL、PostgreSQL
- **玩家账号体系**：注册邮箱 6 位验证码校验、用户名/邮箱登录、邮箱验证码重置密码、JWT 鉴权、游客隔离（游客仅限本地存储与使用导出码）
- **SMTP 邮件服务**：纯 Go 标准库实现，支持 465 SSL/TLS（QQ/163/阿里云）与 587 STARTTLS（Gmail/Outlook），支持 `config.json`、环境变量及 `/admin` 后台实时配置与测试发信；未开启 SMTP 时自动进入开发演示模式（控制台输出验证码）
- **有限服务器存储栏位**：全局默认栏位上限 + 管理员可对每个玩家单独设限与清理
- **导出码分享系统**：登录玩家上传配置/沙盒生成唯一导出码，其他玩家（含游客）凭导出码拉取保存
- **实时 PVP 对战房间**：公开房间列表、密码保护、隐藏房间（仅房间码查找）、服务器+房主双层单位种类/数量限制、阵营部署区边界强校验、WebSocket 实时同步与 RTS 指挥转发
- **内置管理后台 Web**：访问 `http://localhost:8080/admin`

## 快速启动

```bash
go run .
```

首次运行会自动生成 `config.json` 与 `./data/battleship.db`（SQLite），并初始化默认管理员 `admin / admin123`。

## 切换数据库（SQLite / MySQL / PostgreSQL）

修改 `config.json` 中的 `dbDriver` 和 `dbDsn`（参考 `config.example.json`），或通过环境变量指定：
- `DB_DRIVER`: `sqlite` | `mysql` | `postgres`
- `DB_DSN`: 对应数据库连接串
- `SERVER_PORT`: 默认 `8080`
- `ADMIN_USER` / `ADMIN_PASS`: 首次启动初始化管理员账号密码
