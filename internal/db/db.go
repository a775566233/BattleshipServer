package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"BattleshipServer/internal/models"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound       = errors.New("record not found")
	ErrDuplicate      = errors.New("duplicate record")
	ErrDuplicateEmail = errors.New("duplicate email")
	ErrSlotLimitHit   = errors.New("save slot limit reached")
)

type Store struct {
	SQL    *sql.DB
	Driver string // "sqlite" | "mysql" | "postgres"
}

func Open(driver, dsn string) (*Store, error) {
	driver = strings.ToLower(strings.TrimSpace(driver))
	if driver == "postgresql" || driver == "pg" {
		driver = "postgres"
	}

	var sqlDriver string
	switch driver {
	case "sqlite":
		sqlDriver = "sqlite"
		if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
			dir := filepath.Dir(dsn)
			if dir != "" && dir != "." {
				_ = os.MkdirAll(dir, 0755)
			}
		}
	case "mysql":
		sqlDriver = "mysql"
	case "postgres":
		sqlDriver = "pgx"
	default:
		return nil, fmt.Errorf("unsupported dbDriver %q (must be sqlite, mysql, or postgres)", driver)
	}

	conn, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s db: %w", driver, err)
	}
	if driver == "sqlite" {
		conn.SetMaxOpenConns(1) // prevent SQLITE_BUSY on concurrent writes
	} else {
		conn.SetMaxOpenConns(25)
		conn.SetMaxIdleConns(5)
		conn.SetConnMaxLifetime(5 * time.Minute)
	}

	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ping %s db: %w", driver, err)
	}

	s := &Store{SQL: conn, Driver: driver}
	if err := s.migrate(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate %s db: %w", driver, err)
	}
	return s, nil
}

// rebind converts '?' placeholders into '$1, $2...' for PostgreSQL while leaving SQLite/MySQL unchanged.
func (s *Store) rebind(q string) string {
	if s.Driver != "postgres" {
		return q
	}
	var b strings.Builder
	idx := 1
	for i := 0; i < len(q); i++ {
		if q[i] == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(idx))
			idx++
		} else {
			b.WriteByte(q[i])
		}
	}
	return b.String()
}

func (s *Store) migrate() error {
	var stmts []string
	switch s.Driver {
	case "sqlite":
		stmts = []string{
			`PRAGMA journal_mode = WAL;`,
			`PRAGMA busy_timeout = 5000;`,
			`PRAGMA foreign_keys = ON;`,
			`CREATE TABLE IF NOT EXISTS users (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				username TEXT NOT NULL UNIQUE,
				email TEXT NULL,
				email_verified INTEGER NOT NULL DEFAULT 0,
				password_hash TEXT NOT NULL,
				role TEXT NOT NULL DEFAULT 'user',
				max_slots INTEGER NULL,
				banned INTEGER NOT NULL DEFAULT 0,
				created_at DATETIME NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS email_verifications (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				email TEXT NOT NULL,
				purpose TEXT NOT NULL,
				code_hash TEXT NOT NULL,
				attempts INTEGER NOT NULL DEFAULT 0,
				used INTEGER NOT NULL DEFAULT 0,
				expires_at DATETIME NOT NULL,
				created_at DATETIME NOT NULL
			);`,
			`CREATE INDEX IF NOT EXISTS idx_email_verif_lookup ON email_verifications(email, purpose, created_at);`,
			`CREATE TABLE IF NOT EXISTS server_settings (
				setting_key TEXT PRIMARY KEY,
				setting_val TEXT NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS save_slots (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				user_id INTEGER NOT NULL,
				name TEXT NOT NULL,
				mode TEXT NOT NULL DEFAULT 'sandbox',
				description TEXT NOT NULL DEFAULT '',
				payload_json TEXT NOT NULL,
				updated_at DATETIME NOT NULL,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			);`,
			`CREATE TABLE IF NOT EXISTS export_codes (
				code TEXT PRIMARY KEY,
				author_id INTEGER NULL,
				author_name TEXT NOT NULL,
				title TEXT NOT NULL,
				mode TEXT NOT NULL DEFAULT 'sandbox',
				description TEXT NOT NULL DEFAULT '',
				payload_json TEXT NOT NULL,
				downloads INTEGER NOT NULL DEFAULT 0,
				created_at DATETIME NOT NULL
			);`,
		}
	case "mysql":
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS users (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				username VARCHAR(64) NOT NULL UNIQUE,
				email VARCHAR(191) NULL,
				email_verified TINYINT(1) NOT NULL DEFAULT 0,
				password_hash VARCHAR(255) NOT NULL,
				role VARCHAR(16) NOT NULL DEFAULT 'user',
				max_slots INT NULL,
				banned TINYINT(1) NOT NULL DEFAULT 0,
				created_at DATETIME NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`,
			`CREATE TABLE IF NOT EXISTS email_verifications (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				email VARCHAR(191) NOT NULL,
				purpose VARCHAR(32) NOT NULL,
				code_hash VARCHAR(128) NOT NULL,
				attempts INT NOT NULL DEFAULT 0,
				used TINYINT(1) NOT NULL DEFAULT 0,
				expires_at DATETIME NOT NULL,
				created_at DATETIME NOT NULL,
				INDEX idx_email_verif_lookup (email, purpose, created_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`,
			`CREATE TABLE IF NOT EXISTS server_settings (
				setting_key VARCHAR(64) PRIMARY KEY,
				setting_val LONGTEXT NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`,
			`CREATE TABLE IF NOT EXISTS save_slots (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				user_id BIGINT NOT NULL,
				name VARCHAR(120) NOT NULL,
				mode VARCHAR(32) NOT NULL DEFAULT 'sandbox',
				description VARCHAR(255) NOT NULL DEFAULT '',
				payload_json LONGTEXT NOT NULL,
				updated_at DATETIME NOT NULL,
				INDEX idx_save_user (user_id),
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`,
			`CREATE TABLE IF NOT EXISTS export_codes (
				code VARCHAR(24) PRIMARY KEY,
				author_id BIGINT NULL,
				author_name VARCHAR(64) NOT NULL,
				title VARCHAR(120) NOT NULL,
				mode VARCHAR(32) NOT NULL DEFAULT 'sandbox',
				description VARCHAR(255) NOT NULL DEFAULT '',
				payload_json LONGTEXT NOT NULL,
				downloads INT NOT NULL DEFAULT 0,
				created_at DATETIME NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`,
		}
	case "postgres":
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS users (
				id BIGSERIAL PRIMARY KEY,
				username VARCHAR(64) NOT NULL UNIQUE,
				email VARCHAR(191) NULL,
				email_verified BOOLEAN NOT NULL DEFAULT FALSE,
				password_hash VARCHAR(255) NOT NULL,
				role VARCHAR(16) NOT NULL DEFAULT 'user',
				max_slots INT NULL,
				banned BOOLEAN NOT NULL DEFAULT FALSE,
				created_at TIMESTAMPTZ NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS email_verifications (
				id BIGSERIAL PRIMARY KEY,
				email VARCHAR(191) NOT NULL,
				purpose VARCHAR(32) NOT NULL,
				code_hash VARCHAR(128) NOT NULL,
				attempts INT NOT NULL DEFAULT 0,
				used BOOLEAN NOT NULL DEFAULT FALSE,
				expires_at TIMESTAMPTZ NOT NULL,
				created_at TIMESTAMPTZ NOT NULL
			);`,
			`CREATE INDEX IF NOT EXISTS idx_email_verif_lookup ON email_verifications(email, purpose, created_at);`,
			`CREATE TABLE IF NOT EXISTS server_settings (
				setting_key VARCHAR(64) PRIMARY KEY,
				setting_val TEXT NOT NULL
			);`,
			`CREATE TABLE IF NOT EXISTS save_slots (
				id BIGSERIAL PRIMARY KEY,
				user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				name VARCHAR(120) NOT NULL,
				mode VARCHAR(32) NOT NULL DEFAULT 'sandbox',
				description VARCHAR(255) NOT NULL DEFAULT '',
				payload_json TEXT NOT NULL,
				updated_at TIMESTAMPTZ NOT NULL
			);`,
			`CREATE INDEX IF NOT EXISTS idx_save_user ON save_slots(user_id);`,
			`CREATE TABLE IF NOT EXISTS export_codes (
				code VARCHAR(24) PRIMARY KEY,
				author_id BIGINT NULL,
				author_name VARCHAR(64) NOT NULL,
				title VARCHAR(120) NOT NULL,
				mode VARCHAR(32) NOT NULL DEFAULT 'sandbox',
				description VARCHAR(255) NOT NULL DEFAULT '',
				payload_json TEXT NOT NULL,
				downloads INT NOT NULL DEFAULT 0,
				created_at TIMESTAMPTZ NOT NULL
			);`,
		}
	}

	for _, stmt := range stmts {
		if _, err := s.SQL.Exec(stmt); err != nil {
			return fmt.Errorf("exec migration: %w", err)
		}
	}
	if err := s.migrateUserEmailColumns(); err != nil {
		return fmt.Errorf("migrate user email columns: %w", err)
	}
	return nil
}

func (s *Store) migrateUserEmailColumns() error {
	switch s.Driver {
	case "sqlite":
		rows, err := s.SQL.Query(`PRAGMA table_info(users)`)
		if err != nil {
			return err
		}
		cols := map[string]bool{}
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull int
			var dflt any
			var pk int
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
				cols[strings.ToLower(name)] = true
			}
		}
		_ = rows.Close()
		if !cols["email"] {
			if _, err := s.SQL.Exec(`ALTER TABLE users ADD COLUMN email TEXT NULL`); err != nil {
				return err
			}
		}
		if !cols["email_verified"] {
			if _, err := s.SQL.Exec(`ALTER TABLE users ADD COLUMN email_verified INTEGER NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
		_, err = s.SQL.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_unique ON users(email) WHERE email IS NOT NULL AND email <> ''`)
		return err

	case "mysql":
		rows, err := s.SQL.Query(`SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users'`)
		if err != nil {
			return err
		}
		cols := map[string]bool{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err == nil {
				cols[strings.ToLower(name)] = true
			}
		}
		_ = rows.Close()
		if !cols["email"] {
			if _, err := s.SQL.Exec(`ALTER TABLE users ADD COLUMN email VARCHAR(191) NULL`); err != nil {
				return err
			}
		}
		if !cols["email_verified"] {
			if _, err := s.SQL.Exec(`ALTER TABLE users ADD COLUMN email_verified TINYINT(1) NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
		var idxCount int
		_ = s.SQL.QueryRow(`SELECT COUNT(*) FROM INFORMATION_SCHEMA.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND INDEX_NAME = 'idx_users_email_unique'`).Scan(&idxCount)
		if idxCount == 0 {
			if _, err := s.SQL.Exec(`CREATE UNIQUE INDEX idx_users_email_unique ON users(email)`); err != nil {
				return err
			}
		}
		return nil

	case "postgres":
		for _, q := range []string{
			`ALTER TABLE users ADD COLUMN IF NOT EXISTS email VARCHAR(191) NULL`,
			`ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified BOOLEAN NOT NULL DEFAULT FALSE`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_unique ON users(email) WHERE email IS NOT NULL AND email <> ''`,
		} {
			if _, err := s.SQL.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

func (s *Store) SeedDefaults(adminUser, adminPass string, defaultMaxSlots int) error {
	// Ensure default_max_slots setting exists
	if _, err := s.GetSetting("default_max_slots"); errors.Is(err, ErrNotFound) {
		if err := s.SetSetting("default_max_slots", strconv.Itoa(defaultMaxSlots)); err != nil {
			return err
		}
	}
	// Ensure pvp_limits setting exists
	if _, err := s.GetSetting("pvp_limits"); errors.Is(err, ErrNotFound) {
		b, _ := json.Marshal(models.DefaultPVPLimits())
		if err := s.SetSetting("pvp_limits", string(b)); err != nil {
			return err
		}
	}
	// Ensure default admin account exists
	if _, err := s.GetUserByUsername(adminUser); errors.Is(err, ErrNotFound) {
		hash, err := bcrypt.GenerateFromPassword([]byte(adminPass), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		_, err = s.CreateUser(adminUser, string(hash), "admin")
		if err != nil && !errors.Is(err, ErrDuplicate) {
			return err
		}
	}
	return nil
}

func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.SQL.QueryRow(s.rebind(`SELECT setting_val FROM server_settings WHERE setting_key = ?`), key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (s *Store) SetSetting(key, val string) error {
	var q string
	switch s.Driver {
	case "mysql":
		q = `INSERT INTO server_settings (setting_key, setting_val) VALUES (?, ?) ON DUPLICATE KEY UPDATE setting_val = VALUES(setting_val)`
	default: // sqlite & postgres both support ON CONFLICT
		q = `INSERT INTO server_settings (setting_key, setting_val) VALUES (?, ?) ON CONFLICT(setting_key) DO UPDATE SET setting_val = excluded.setting_val`
	}
	_, err := s.SQL.Exec(s.rebind(q), key, val)
	return err
}

func (s *Store) GetDefaultMaxSlots() int {
	val, err := s.GetSetting("default_max_slots")
	if err != nil {
		return 5
	}
	n, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil || n < 0 {
		return 5
	}
	return n
}

func (s *Store) GetPVPLimits() models.PVPLimits {
	val, err := s.GetSetting("pvp_limits")
	if err != nil {
		return models.DefaultPVPLimits()
	}
	var lim models.PVPLimits
	if err := json.Unmarshal([]byte(val), &lim); err != nil {
		return models.DefaultPVPLimits()
	}
	def := models.DefaultPVPLimits()
	if lim.MaxShipsPerFleet <= 0 {
		lim.MaxShipsPerFleet = def.MaxShipsPerFleet
	}
	if lim.MaxTotalTons <= 0 {
		lim.MaxTotalTons = def.MaxTotalTons
	}
	if len(lim.AllowedCategories) == 0 {
		lim.AllowedCategories = def.AllowedCategories
	}
	if lim.MaxPerCategory == nil {
		lim.MaxPerCategory = def.MaxPerCategory
	}
	if lim.AllowedUnitTypes == nil {
		lim.AllowedUnitTypes = def.AllowedUnitTypes
	}
	if lim.MaxPerUnitType == nil {
		lim.MaxPerUnitType = def.MaxPerUnitType
	} else {
		_, hadAmphibShip := lim.MaxPerUnitType["amphibious_ship"]
		for k, v := range def.MaxPerUnitType {
			if _, ok := lim.MaxPerUnitType[k]; !ok {
				lim.MaxPerUnitType[k] = v
			}
		}
		if !hadAmphibShip {
			found := false
			for _, u := range lim.AllowedUnitTypes {
				if u == "amphibious_ship" {
					found = true
					break
				}
			}
			if !found {
				lim.AllowedUnitTypes = append(lim.AllowedUnitTypes, "amphibious_ship")
			}
		}
		// Migrate legacy discrete trench count (e.g. 10) to continuous length in meters
		if tv, ok := lim.MaxPerUnitType["trench"]; ok && tv > 0 && tv <= 50 {
			lim.MaxPerUnitType["trench"] = def.MaxPerUnitType["trench"]
		}
	}
	return lim
}

func (s *Store) SetPVPLimits(lim models.PVPLimits) error {
	b, err := json.Marshal(lim)
	if err != nil {
		return err
	}
	return s.SetSetting("pvp_limits", string(b))
}

func (s *Store) GetEmailConfig(fallback models.EmailConfig) models.EmailConfig {
	val, err := s.GetSetting("email_config")
	if err != nil {
		return fallback.Normalize()
	}
	var cfg models.EmailConfig
	if err := json.Unmarshal([]byte(val), &cfg); err != nil {
		return fallback.Normalize()
	}
	return cfg.Normalize()
}

func (s *Store) SetEmailConfig(cfg models.EmailConfig) error {
	b, err := json.Marshal(cfg.Normalize())
	if err != nil {
		return err
	}
	return s.SetSetting("email_config", string(b))
}

func (s *Store) CreateUser(username, passwordHash, role string) (*models.User, error) {
	return s.CreateUserWithEmail(username, "", passwordHash, role, false)
}

func (s *Store) CreateUserWithEmail(username, email, passwordHash, role string, emailVerified bool) (*models.User, error) {
	now := time.Now().UTC()
	normEmail := strings.ToLower(strings.TrimSpace(email))
	var emailArg sql.NullString
	if normEmail != "" {
		emailArg = sql.NullString{String: normEmail, Valid: true}
	}
	var verArg any = 0
	if s.Driver == "postgres" {
		verArg = emailVerified
	} else if emailVerified {
		verArg = 1
	}

	var id int64
	if s.Driver == "postgres" {
		err := s.SQL.QueryRow(
			s.rebind(`INSERT INTO users (username, email, email_verified, password_hash, role, banned, created_at) VALUES (?, ?, ?, ?, ?, FALSE, ?) RETURNING id`),
			username, emailArg, verArg, passwordHash, role, now,
		).Scan(&id)
		if err != nil {
			lower := strings.ToLower(err.Error())
			if strings.Contains(lower, "email") && (strings.Contains(lower, "unique") || strings.Contains(lower, "duplicate")) {
				return nil, ErrDuplicateEmail
			}
			if strings.Contains(lower, "unique") || strings.Contains(lower, "duplicate") {
				return nil, ErrDuplicate
			}
			return nil, err
		}
	} else {
		res, err := s.SQL.Exec(
			s.rebind(`INSERT INTO users (username, email, email_verified, password_hash, role, banned, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)`),
			username, emailArg, verArg, passwordHash, role, now,
		)
		if err != nil {
			lower := strings.ToLower(err.Error())
			if strings.Contains(lower, "email") && (strings.Contains(lower, "unique") || strings.Contains(lower, "duplicate")) {
				return nil, ErrDuplicateEmail
			}
			if strings.Contains(lower, "unique") || strings.Contains(lower, "duplicate") {
				return nil, ErrDuplicate
			}
			return nil, err
		}
		id, _ = res.LastInsertId()
	}
	return s.GetUserByID(id)
}

func (s *Store) scanUser(row interface{ Scan(dest ...any) error }) (*models.User, error) {
	u := &models.User{}
	var emailNull sql.NullString
	var emailVerRaw any
	var maxSlots sql.NullInt64
	var bannedRaw any
	var createdRaw any
	if err := row.Scan(&u.ID, &u.Username, &emailNull, &emailVerRaw, &u.PasswordHash, &u.Role, &maxSlots, &bannedRaw, &createdRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if emailNull.Valid {
		u.Email = emailNull.String
	}
	u.EmailVerified = toBool(emailVerRaw)
	if maxSlots.Valid {
		v := int(maxSlots.Int64)
		u.MaxSlots = &v
	}
	u.Banned = toBool(bannedRaw)
	u.CreatedAt = toTime(createdRaw)
	defMax := s.GetDefaultMaxSlots()
	if u.MaxSlots != nil {
		u.EffectiveSlots = *u.MaxSlots
	} else {
		u.EffectiveSlots = defMax
	}
	_ = s.SQL.QueryRow(s.rebind(`SELECT COUNT(*) FROM save_slots WHERE user_id = ?`), u.ID).Scan(&u.UsedSlots)
	return u, nil
}

func (s *Store) GetUserByUsername(username string) (*models.User, error) {
	row := s.SQL.QueryRow(
		s.rebind(`SELECT id, username, email, email_verified, password_hash, role, max_slots, banned, created_at FROM users WHERE username = ?`),
		username,
	)
	return s.scanUser(row)
}

func (s *Store) GetUserByEmail(email string) (*models.User, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	if norm == "" {
		return nil, ErrNotFound
	}
	row := s.SQL.QueryRow(
		s.rebind(`SELECT id, username, email, email_verified, password_hash, role, max_slots, banned, created_at FROM users WHERE email = ?`),
		norm,
	)
	return s.scanUser(row)
}

func (s *Store) GetUserByUsernameOrEmail(identifier string) (*models.User, error) {
	ident := strings.TrimSpace(identifier)
	if ident == "" {
		return nil, ErrNotFound
	}
	u, err := s.GetUserByUsername(ident)
	if err == nil {
		return u, nil
	}
	if strings.Contains(ident, "@") {
		return s.GetUserByEmail(ident)
	}
	return nil, err
}

func (s *Store) GetUserByID(id int64) (*models.User, error) {
	row := s.SQL.QueryRow(
		s.rebind(`SELECT id, username, email, email_verified, password_hash, role, max_slots, banned, created_at FROM users WHERE id = ?`),
		id,
	)
	return s.scanUser(row)
}

func (s *Store) UpdateUserPassword(userID int64, passwordHash string) error {
	res, err := s.SQL.Exec(s.rebind(`UPDATE users SET password_hash = ? WHERE id = ?`), passwordHash, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateEmailVerification(email, purpose, codeHash string, expiresAt time.Time) error {
	now := time.Now().UTC()
	norm := strings.ToLower(strings.TrimSpace(email))
	var usedArg any = 0
	if s.Driver == "postgres" {
		usedArg = false
	}
	_, err := s.SQL.Exec(
		s.rebind(`INSERT INTO email_verifications (email, purpose, code_hash, attempts, used, expires_at, created_at) VALUES (?, ?, ?, 0, ?, ?, ?)`),
		norm, purpose, codeHash, usedArg, expiresAt.UTC(), now,
	)
	return err
}

func (s *Store) GetLatestEmailVerification(email, purpose string) (*models.EmailVerification, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	row := s.SQL.QueryRow(
		s.rebind(`SELECT id, email, purpose, code_hash, attempts, used, expires_at, created_at FROM email_verifications WHERE email = ? AND purpose = ? ORDER BY id DESC LIMIT 1`),
		norm, purpose,
	)
	v := &models.EmailVerification{}
	var usedRaw, expRaw, createdRaw any
	if err := row.Scan(&v.ID, &v.Email, &v.Purpose, &v.CodeHash, &v.Attempts, &usedRaw, &expRaw, &createdRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	v.Used = toBool(usedRaw)
	v.ExpiresAt = toTime(expRaw)
	v.CreatedAt = toTime(createdRaw)
	return v, nil
}

func (s *Store) IncrementVerificationAttempts(id int64) error {
	_, err := s.SQL.Exec(s.rebind(`UPDATE email_verifications SET attempts = attempts + 1 WHERE id = ?`), id)
	return err
}

func (s *Store) MarkVerificationUsed(id int64) error {
	var usedArg any = 1
	if s.Driver == "postgres" {
		usedArg = true
	}
	_, err := s.SQL.Exec(s.rebind(`UPDATE email_verifications SET used = ? WHERE id = ?`), usedArg, id)
	return err
}

func (s *Store) ListUsers(query string) ([]*models.User, error) {
	// Fetch global default BEFORE opening rows so SQLite single-conn pool never deadlocks!
	defMax := s.GetDefaultMaxSlots()

	var rows *sql.Rows
	var err error
	if strings.TrimSpace(query) != "" {
		like := "%" + strings.TrimSpace(query) + "%"
		rows, err = s.SQL.Query(
			s.rebind(`SELECT id, username, email, email_verified, password_hash, role, max_slots, banned, created_at FROM users WHERE username LIKE ? OR COALESCE(email, '') LIKE ? ORDER BY id ASC`),
			like, like,
		)
	} else {
		rows, err = s.SQL.Query(`SELECT id, username, email, email_verified, password_hash, role, max_slots, banned, created_at FROM users ORDER BY id ASC`)
	}
	if err != nil {
		return nil, err
	}

	out := make([]*models.User, 0)
	for rows.Next() {
		u := &models.User{}
		var emailNull sql.NullString
		var emailVerRaw any
		var maxSlots sql.NullInt64
		var bannedRaw, createdRaw any
		if err := rows.Scan(&u.ID, &u.Username, &emailNull, &emailVerRaw, &u.PasswordHash, &u.Role, &maxSlots, &bannedRaw, &createdRaw); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if emailNull.Valid {
			u.Email = emailNull.String
		}
		u.EmailVerified = toBool(emailVerRaw)
		if maxSlots.Valid {
			v := int(maxSlots.Int64)
			u.MaxSlots = &v
			u.EffectiveSlots = v
		} else {
			u.EffectiveSlots = defMax
		}
		u.Banned = toBool(bannedRaw)
		u.CreatedAt = toTime(createdRaw)
		out = append(out, u)
	}
	_ = rows.Close()

	// Fill used slot counts AFTER explicitly closing rows!
	for _, u := range out {
		_ = s.SQL.QueryRow(s.rebind(`SELECT COUNT(*) FROM save_slots WHERE user_id = ?`), u.ID).Scan(&u.UsedSlots)
	}
	return out, nil
}

func (s *Store) UpdateUserAdmin(id int64, maxSlots *int, useDefaultSlots bool, banned *bool, role *string) error {
	if useDefaultSlots {
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET max_slots = NULL WHERE id = ?`), id); err != nil {
			return err
		}
	} else if maxSlots != nil {
		v := *maxSlots
		if v < 0 {
			v = 0
		}
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET max_slots = ? WHERE id = ?`), v, id); err != nil {
			return err
		}
	}
	if banned != nil {
		var bVal any = 0
		if s.Driver == "postgres" {
			bVal = *banned
		} else if *banned {
			bVal = 1
		}
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET banned = ? WHERE id = ?`), bVal, id); err != nil {
			return err
		}
	}
	if role != nil && (*role == "user" || *role == "admin") {
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET role = ? WHERE id = ?`), *role, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CountAdmins() int {
	var cnt int
	_ = s.SQL.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&cnt)
	return cnt
}

func (s *Store) UpdateUserProfileAdmin(
	id int64,
	username *string,
	email *string,
	clearEmail bool,
	emailVerified *bool,
	passwordHash *string,
) error {
	if username != nil {
		uName := strings.TrimSpace(*username)
		if uName != "" {
			if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET username = ? WHERE id = ?`), uName, id); err != nil {
				low := strings.ToLower(err.Error())
				if strings.Contains(low, "unique") || strings.Contains(low, "duplicate") {
					return ErrDuplicate
				}
				return err
			}
		}
	}
	if clearEmail {
		var verArg any = 0
		if s.Driver == "postgres" {
			verArg = false
		}
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET email = NULL, email_verified = ? WHERE id = ?`), verArg, id); err != nil {
			return err
		}
	} else if email != nil {
		norm := strings.ToLower(strings.TrimSpace(*email))
		var emailArg any = nil
		if norm != "" {
			emailArg = norm
		}
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET email = ? WHERE id = ?`), emailArg, id); err != nil {
			low := strings.ToLower(err.Error())
			if strings.Contains(low, "unique") || strings.Contains(low, "duplicate") {
				return ErrDuplicateEmail
			}
			return err
		}
	}
	if emailVerified != nil && !clearEmail {
		var verArg any = 0
		if s.Driver == "postgres" {
			verArg = *emailVerified
		} else if *emailVerified {
			verArg = 1
		}
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET email_verified = ? WHERE id = ?`), verArg, id); err != nil {
			return err
		}
	}
	if passwordHash != nil && *passwordHash != "" {
		if _, err := s.SQL.Exec(s.rebind(`UPDATE users SET password_hash = ? WHERE id = ?`), *passwordHash, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteUser(id int64) error {
	if _, err := s.SQL.Exec(s.rebind(`DELETE FROM save_slots WHERE user_id = ?`), id); err != nil {
		return err
	}
	_, _ = s.SQL.Exec(s.rebind(`UPDATE exports SET author_id = NULL WHERE author_id = ?`), id)
	res, err := s.SQL.Exec(s.rebind(`DELETE FROM users WHERE id = ?`), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListSaveSlots(userID int64) ([]*models.SaveSlot, error) {
	rows, err := s.SQL.Query(
		s.rebind(`SELECT id, user_id, name, mode, description, payload_json, updated_at FROM save_slots WHERE user_id = ? ORDER BY updated_at DESC`),
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*models.SaveSlot, 0)
	for rows.Next() {
		sl := &models.SaveSlot{}
		var upd any
		if err := rows.Scan(&sl.ID, &sl.UserID, &sl.Name, &sl.Mode, &sl.Description, &sl.PayloadJSON, &upd); err != nil {
			return nil, err
		}
		sl.UpdatedAt = toTime(upd)
		out = append(out, sl)
	}
	return out, nil
}

func (s *Store) CreateSaveSlot(userID int64, name, mode, desc, payloadJSON string) (*models.SaveSlot, error) {
	u, err := s.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	if u.UsedSlots >= u.EffectiveSlots {
		return nil, ErrSlotLimitHit
	}
	now := time.Now().UTC()
	var id int64
	if s.Driver == "postgres" {
		err = s.SQL.QueryRow(
			s.rebind(`INSERT INTO save_slots (user_id, name, mode, description, payload_json, updated_at) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`),
			userID, name, mode, desc, payloadJSON, now,
		).Scan(&id)
	} else {
		var res sql.Result
		res, err = s.SQL.Exec(
			s.rebind(`INSERT INTO save_slots (user_id, name, mode, description, payload_json, updated_at) VALUES (?, ?, ?, ?, ?, ?)`),
			userID, name, mode, desc, payloadJSON, now,
		)
		if err == nil {
			id, _ = res.LastInsertId()
		}
	}
	if err != nil {
		return nil, err
	}
	return &models.SaveSlot{
		ID:          id,
		UserID:      userID,
		Name:        name,
		Mode:        mode,
		Description: desc,
		PayloadJSON: payloadJSON,
		UpdatedAt:   now,
	}, nil
}

func (s *Store) UpdateSaveSlot(slotID, userID int64, name, mode, desc, payloadJSON string) (*models.SaveSlot, error) {
	now := time.Now().UTC()
	res, err := s.SQL.Exec(
		s.rebind(`UPDATE save_slots SET name = ?, mode = ?, description = ?, payload_json = ?, updated_at = ? WHERE id = ? AND user_id = ?`),
		name, mode, desc, payloadJSON, now, slotID, userID,
	)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return &models.SaveSlot{
		ID:          slotID,
		UserID:      userID,
		Name:        name,
		Mode:        mode,
		Description: desc,
		PayloadJSON: payloadJSON,
		UpdatedAt:   now,
	}, nil
}

func (s *Store) DeleteSaveSlot(slotID, userID int64, isAdmin bool) error {
	var res sql.Result
	var err error
	if isAdmin {
		res, err = s.SQL.Exec(s.rebind(`DELETE FROM save_slots WHERE id = ?`), slotID)
	} else {
		res, err = s.SQL.Exec(s.rebind(`DELETE FROM save_slots WHERE id = ? AND user_id = ?`), slotID, userID)
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateExport(code string, authorID *int64, authorName, title, mode, desc, payloadJSON string) (*models.ExportRecord, error) {
	now := time.Now().UTC()
	_, err := s.SQL.Exec(
		s.rebind(`INSERT INTO export_codes (code, author_id, author_name, title, mode, description, payload_json, downloads, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?)`),
		code, authorID, authorName, title, mode, desc, payloadJSON, now,
	)
	if err != nil {
		return nil, err
	}
	return &models.ExportRecord{
		Code:        code,
		AuthorID:    authorID,
		AuthorName:  authorName,
		Title:       title,
		Mode:        mode,
		Description: desc,
		PayloadJSON: payloadJSON,
		Downloads:   0,
		CreatedAt:   now,
	}, nil
}

func (s *Store) GetExportByCode(code string, incrementDownload bool) (*models.ExportRecord, error) {
	rec := &models.ExportRecord{}
	var authorID sql.NullInt64
	var createdRaw any
	err := s.SQL.QueryRow(
		s.rebind(`SELECT code, author_id, author_name, title, mode, description, payload_json, downloads, created_at FROM export_codes WHERE code = ?`),
		strings.ToUpper(strings.TrimSpace(code)),
	).Scan(&rec.Code, &authorID, &rec.AuthorName, &rec.Title, &rec.Mode, &rec.Description, &rec.PayloadJSON, &rec.Downloads, &createdRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if authorID.Valid {
		v := authorID.Int64
		rec.AuthorID = &v
	}
	rec.CreatedAt = toTime(createdRaw)
	if incrementDownload {
		_, _ = s.SQL.Exec(s.rebind(`UPDATE export_codes SET downloads = downloads + 1 WHERE code = ?`), rec.Code)
		rec.Downloads++
	}
	return rec, nil
}

func (s *Store) ListExports(limit int) ([]*models.ExportRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.SQL.Query(
		s.rebind(`SELECT code, author_id, author_name, title, mode, description, downloads, created_at FROM export_codes ORDER BY created_at DESC LIMIT ?`),
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*models.ExportRecord, 0)
	for rows.Next() {
		rec := &models.ExportRecord{}
		var authorID sql.NullInt64
		var createdRaw any
		if err := rows.Scan(&rec.Code, &authorID, &rec.AuthorName, &rec.Title, &rec.Mode, &rec.Description, &rec.Downloads, &createdRaw); err != nil {
			return nil, err
		}
		if authorID.Valid {
			v := authorID.Int64
			rec.AuthorID = &v
		}
		rec.CreatedAt = toTime(createdRaw)
		out = append(out, rec)
	}
	return out, nil
}

func (s *Store) DeleteExport(code string) error {
	res, err := s.SQL.Exec(s.rebind(`DELETE FROM export_codes WHERE code = ?`), strings.ToUpper(strings.TrimSpace(code)))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetDashboardStats(activeRooms int) models.AdminDashboardStats {
	st := models.AdminDashboardStats{
		DBDriver:        s.Driver,
		ActiveRooms:     activeRooms,
		DefaultMaxSlots: s.GetDefaultMaxSlots(),
	}
	_ = s.SQL.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&st.TotalUsers)
	_ = s.SQL.QueryRow(`SELECT COUNT(*) FROM save_slots`).Scan(&st.TotalSaves)
	_ = s.SQL.QueryRow(`SELECT COUNT(*) FROM export_codes`).Scan(&st.TotalExports)
	return st
}

func toBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int64:
		return t != 0
	case int:
		return t != 0
	case []byte:
		return string(t) == "1" || strings.EqualFold(string(t), "true")
	case string:
		return t == "1" || strings.EqualFold(t, "true")
	}
	return false
}

func toTime(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case string:
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05"} {
			if parsed, err := time.Parse(layout, t); err == nil {
				return parsed
			}
		}
	case []byte:
		return toTime(string(t))
	}
	return time.Now().UTC()
}
