package models

import "time"

type User struct {
	ID             int64     `json:"id"`
	Username       string    `json:"username"`
	Email          string    `json:"email"`
	EmailVerified  bool      `json:"emailVerified"`
	PasswordHash   string    `json:"-"`
	Role           string    `json:"role"` // "user" | "admin"
	MaxSlots       *int      `json:"maxSlots"`
	EffectiveSlots int       `json:"effectiveMaxSlots"`
	UsedSlots      int       `json:"usedSlots"`
	Banned         bool      `json:"banned"`
	CreatedAt      time.Time `json:"createdAt"`
}

type EmailVerification struct {
	ID        int64     `json:"id"`
	Email     string    `json:"email"`
	Purpose   string    `json:"purpose"` // "register" | "reset_password"
	CodeHash  string    `json:"-"`
	Attempts  int       `json:"attempts"`
	Used      bool      `json:"used"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

type EmailConfig struct {
	Enabled     bool   `json:"enabled"`
	SMTPHost    string `json:"smtpHost"`
	SMTPPort    int    `json:"smtpPort"`
	SMTPUser    string `json:"smtpUser"`
	SMTPPass    string `json:"smtpPass,omitempty"`
	FromName    string `json:"fromName"`
	FromEmail   string `json:"fromEmail"`
	UseSSL      bool   `json:"useSsl"`
	CodeTTLMin  int    `json:"codeTtlMin"`
	ResendSec   int    `json:"resendSec"`
	DevEchoCode bool   `json:"devEchoCode"`
}

type EmailConfigPublic struct {
	Enabled     bool   `json:"enabled"`
	SMTPHost    string `json:"smtpHost"`
	SMTPPort    int    `json:"smtpPort"`
	SMTPUser    string `json:"smtpUser"`
	HasSMTPPass bool   `json:"hasSmtpPass"`
	FromName    string `json:"fromName"`
	FromEmail   string `json:"fromEmail"`
	UseSSL      bool   `json:"useSsl"`
	CodeTTLMin  int    `json:"codeTtlMin"`
	ResendSec   int    `json:"resendSec"`
	DevEchoCode bool   `json:"devEchoCode"`
}

func DefaultEmailConfig() EmailConfig {
	return EmailConfig{
		Enabled:     false,
		SMTPHost:    "",
		SMTPPort:    465,
		SMTPUser:    "",
		SMTPPass:    "",
		FromName:    "舰队对决 BattleshipServer",
		FromEmail:   "",
		UseSSL:      true,
		CodeTTLMin:  10,
		ResendSec:   60,
		DevEchoCode: true,
	}
}

func (c EmailConfig) Normalize() EmailConfig {
	def := DefaultEmailConfig()
	if c.SMTPPort <= 0 {
		c.SMTPPort = def.SMTPPort
	}
	if c.FromName == "" {
		c.FromName = def.FromName
	}
	if c.CodeTTLMin < 1 {
		c.CodeTTLMin = def.CodeTTLMin
	}
	if c.CodeTTLMin > 60 {
		c.CodeTTLMin = 60
	}
	if c.ResendSec < 5 {
		c.ResendSec = def.ResendSec
	}
	if c.ResendSec > 600 {
		c.ResendSec = 600
	}
	return c
}

func (c EmailConfig) ToPublic() EmailConfigPublic {
	c = c.Normalize()
	return EmailConfigPublic{
		Enabled:     c.Enabled,
		SMTPHost:    c.SMTPHost,
		SMTPPort:    c.SMTPPort,
		SMTPUser:    c.SMTPUser,
		HasSMTPPass: c.SMTPPass != "",
		FromName:    c.FromName,
		FromEmail:   c.FromEmail,
		UseSSL:      c.UseSSL,
		CodeTTLMin:  c.CodeTTLMin,
		ResendSec:   c.ResendSec,
		DevEchoCode: c.DevEchoCode,
	}
}

type SaveSlot struct {
	ID          int64     `json:"id"`
	UserID      int64     `json:"userId"`
	Username    string    `json:"username,omitempty"`
	Name        string    `json:"name"`
	Mode        string    `json:"mode"` // "demo" | "sandbox" | "pvp"
	Description string    `json:"description"`
	PayloadJSON string    `json:"payloadJson"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type ExportRecord struct {
	Code        string    `json:"code"`
	AuthorID    *int64    `json:"authorId,omitempty"`
	AuthorName  string    `json:"authorName"`
	Title       string    `json:"title"`
	Mode        string    `json:"mode"`
	Description string    `json:"description"`
	PayloadJSON string    `json:"payloadJson,omitempty"`
	Downloads   int       `json:"downloads"`
	CreatedAt   time.Time `json:"createdAt"`
}

type PVPLimits struct {
	MaxShipsPerFleet  int            `json:"maxShipsPerFleet"`
	MaxTotalTons      int            `json:"maxTotalTons"`
	AllowedCategories []string       `json:"allowedCategories"` // ["BB","BC","CA","CL","DD","TB","CV"]
	MaxPerCategory    map[string]int `json:"maxPerCategory"`
	AllowedShipIds    []string       `json:"allowedShipIds"` // empty = all ships within allowedCategories
	// Extended amphibious, land fortification, ground combat & aviation unit limits:
	// coastal_battery | airfield | pillbox | at_bunker | aa_fort | trench | tank | artillery | infantry | landing_craft | aircraft
	AllowedUnitTypes  []string       `json:"allowedUnitTypes"`
	MaxPerUnitType    map[string]int `json:"maxPerUnitType"`
	EconomyConfigJSON string         `json:"economyConfigJson,omitempty"`
}

var AllExtraUnitTypes = []string{
	"coastal_battery",
	"airfield",
	"pillbox",
	"at_bunker",
	"aa_fort",
	"trench",
	"tank",
	"artillery",
	"infantry",
	"amphibious_ship",
	"landing_craft",
	"aircraft",
}

func DefaultPVPLimits() PVPLimits {
	return PVPLimits{
		MaxShipsPerFleet:  8,
		MaxTotalTons:      320000,
		AllowedCategories: []string{"BB", "BC", "CA", "CL", "DD", "TB", "CV"},
		MaxPerCategory: map[string]int{
			"BB": 3,
			"BC": 3,
			"CA": 4,
			"CL": 4,
			"DD": 6,
			"TB": 6,
			"CV": 2,
		},
		AllowedShipIds:   []string{},
		AllowedUnitTypes: append([]string(nil), AllExtraUnitTypes...),
		MaxPerUnitType: map[string]int{
			"coastal_battery": 6,
			"airfield":        2,
			"pillbox":         8,
			"at_bunker":       6,
			"aa_fort":         6,
			"trench":          600,
			"tank":            10,
			"artillery":       6,
			"infantry":        16,
			"amphibious_ship": 4,
			"landing_craft":   8,
			"aircraft":        90,
		},
	}
}

// ClampHostLimits ensures a room host can tighten unit restrictions (ships + amphibious/land/fortification/air)
// but NEVER exceed server-side ceilings.
func ClampHostLimits(server PVPLimits, host *PVPLimits) PVPLimits {
	if host == nil {
		return server
	}
	res := PVPLimits{
		MaxShipsPerFleet:  server.MaxShipsPerFleet,
		MaxTotalTons:      server.MaxTotalTons,
		AllowedCategories: make([]string, 0),
		MaxPerCategory:    make(map[string]int),
		AllowedShipIds:    make([]string, 0),
		AllowedUnitTypes:  make([]string, 0),
		MaxPerUnitType:    make(map[string]int),
		EconomyConfigJSON: host.EconomyConfigJSON,
	}

	if host.MaxShipsPerFleet > 0 && host.MaxShipsPerFleet < res.MaxShipsPerFleet {
		res.MaxShipsPerFleet = host.MaxShipsPerFleet
	}
	if host.MaxTotalTons > 0 && host.MaxTotalTons < res.MaxTotalTons {
		res.MaxTotalTons = host.MaxTotalTons
	}

	serverCatSet := make(map[string]bool)
	for _, c := range server.AllowedCategories {
		serverCatSet[c] = true
	}
	if len(host.AllowedCategories) > 0 {
		for _, c := range host.AllowedCategories {
			if serverCatSet[c] {
				res.AllowedCategories = append(res.AllowedCategories, c)
			}
		}
	}
	if len(res.AllowedCategories) == 0 {
		res.AllowedCategories = append(res.AllowedCategories, server.AllowedCategories...)
	}

	for cat, srvMax := range server.MaxPerCategory {
		val := srvMax
		if host.MaxPerCategory != nil {
			if hv, ok := host.MaxPerCategory[cat]; ok && hv >= 0 && hv < val {
				val = hv
			}
		}
		res.MaxPerCategory[cat] = val
	}

	// Clamp amphibious / fortification / ground / air unit types & counts
	srvUnitSet := make(map[string]bool)
	for _, u := range server.AllowedUnitTypes {
		srvUnitSet[u] = true
	}
	if host.AllowedUnitTypes != nil {
		for _, u := range host.AllowedUnitTypes {
			if srvUnitSet[u] {
				res.AllowedUnitTypes = append(res.AllowedUnitTypes, u)
			}
		}
	} else {
		res.AllowedUnitTypes = append(res.AllowedUnitTypes, server.AllowedUnitTypes...)
	}

	for ut, srvMax := range server.MaxPerUnitType {
		val := srvMax
		if host.MaxPerUnitType != nil {
			if hv, ok := host.MaxPerUnitType[ut]; ok && hv >= 0 && hv < val {
				val = hv
			}
		}
		res.MaxPerUnitType[ut] = val
	}

	// Intersect allowedShipIds if server restricts them
	if len(server.AllowedShipIds) > 0 {
		srvShipSet := make(map[string]bool)
		for _, s := range server.AllowedShipIds {
			srvShipSet[s] = true
		}
		if len(host.AllowedShipIds) > 0 {
			for _, s := range host.AllowedShipIds {
				if srvShipSet[s] {
					res.AllowedShipIds = append(res.AllowedShipIds, s)
				}
			}
		} else {
			res.AllowedShipIds = append(res.AllowedShipIds, server.AllowedShipIds...)
		}
	} else if len(host.AllowedShipIds) > 0 {
		res.AllowedShipIds = append(res.AllowedShipIds, host.AllowedShipIds...)
	}

	return res
}

type ShipDeployment struct {
	RosterIdx int     `json:"rosterIdx"`
	ClassID   string  `json:"classId"`
	X         float64 `json:"x"`
	Z         float64 `json:"z"`
	Heading   float64 `json:"heading"`
}

type AdminDashboardStats struct {
	DBDriver        string `json:"dbDriver"`
	TotalUsers      int    `json:"totalUsers"`
	TotalSaves      int    `json:"totalSaves"`
	TotalExports    int    `json:"totalExports"`
	ActiveRooms     int    `json:"activeRooms"`
	DefaultMaxSlots int    `json:"defaultMaxSlots"`
}
