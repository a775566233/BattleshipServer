package room

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"BattleshipServer/internal/models"

	"github.com/gorilla/websocket"
)

var (
	ErrRoomNotFound = errors.New("房间不存在或已关闭")
	ErrWrongPass    = errors.New("房间密码错误")
	ErrRoomFull     = errors.New("房间人数已满")
)

type PlayerSlot struct {
	UserID      int64                   `json:"userId"`
	Username    string                  `json:"username"`
	Fleet       string                  `json:"fleet"` // "teamA" | "teamB"
	Roster      []string                `json:"roster"`
	Deployments []models.ShipDeployment `json:"deployments"`
	Ready       bool                    `json:"ready"`
	DeployReady bool                    `json:"deployReady"`
	Connected   bool                    `json:"connected"`
	conn        *websocket.Conn
	sendMu      sync.Mutex
}

func (p *PlayerSlot) sendJSON(v any) {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	if p.conn == nil {
		return
	}
	_ = p.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = p.conn.WriteJSON(v)
}

type BattleRoom struct {
	ID            string `json:"id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	MapID         string `json:"mapId"`
	CustomMapName string `json:"customMapName,omitempty"`
	CustomMapJSON string `json:"customMapJson,omitempty"`
	PresetName    string `json:"presetName,omitempty"`
	PresetJSON    string `json:"presetJson,omitempty"`
	HasPassword   bool   `json:"hasPassword"`
	password      string
	Hidden        bool             `json:"hidden"`
	Status        string           `json:"status"` // "waiting" | "deploying" | "playing" | "finished"
	HostUserID    int64            `json:"hostUserId"`
	HostName      string           `json:"hostName"`
	Limits        models.PVPLimits `json:"limits"`
	TeamA         *PlayerSlot      `json:"teamA"`
	TeamB         *PlayerSlot      `json:"teamB"`
	BattleSeed    int64            `json:"battleSeed"`
	CreatedAt     time.Time        `json:"createdAt"`
	mu            sync.RWMutex
}

type RoomSummary struct {
	ID            string           `json:"id"`
	Code          string           `json:"code"`
	Name          string           `json:"name"`
	MapID         string           `json:"mapId"`
	HasCustomMap  bool             `json:"hasCustomMap,omitempty"`
	CustomMapName string           `json:"customMapName,omitempty"`
	PresetName    string           `json:"presetName,omitempty"`
	HasPassword   bool             `json:"hasPassword"`
	Hidden        bool             `json:"hidden"`
	Status        string           `json:"status"`
	HostName      string           `json:"hostName"`
	GuestName     string           `json:"guestName,omitempty"`
	PlayerCount   int              `json:"playerCount"`
	MaxPlayers    int              `json:"maxPlayers"`
	Limits        models.PVPLimits `json:"limits"`
	CreatedAt     time.Time        `json:"createdAt"`
}

func (r *BattleRoom) Summary() RoomSummary {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cnt := 0
	guestName := ""
	if r.TeamA != nil {
		cnt++
	}
	if r.TeamB != nil {
		cnt++
		guestName = r.TeamB.Username
	}
	return RoomSummary{
		ID:            r.ID,
		Code:          r.Code,
		Name:          r.Name,
		MapID:         r.MapID,
		HasCustomMap:  r.CustomMapJSON != "",
		CustomMapName: r.CustomMapName,
		PresetName:    r.PresetName,
		HasPassword:   r.HasPassword,
		Hidden:        r.Hidden,
		Status:        r.Status,
		HostName:      r.HostName,
		GuestName:     guestName,
		PlayerCount:   cnt,
		MaxPlayers:    2,
		Limits:        r.Limits,
		CreatedAt:     r.CreatedAt,
	}
}

func (r *BattleRoom) StateSnapshotLocked() map[string]any {
	snap := map[string]any{
		"type":          "room_state",
		"id":            r.ID,
		"code":          r.Code,
		"name":          r.Name,
		"mapId":         r.MapID,
		"hasCustomMap":  r.CustomMapJSON != "",
		"customMapName": r.CustomMapName,
		"presetName":    r.PresetName,
		"hidden":        r.Hidden,
		"status":        r.Status,
		"hostUserId":    r.HostUserID,
		"limits":        r.Limits,
		"teamA":         r.TeamA,
		"teamB":         r.TeamB,
		"battleSeed":    r.BattleSeed,
	}
	if r.CustomMapJSON != "" {
		snap["customMapJson"] = r.CustomMapJSON
	}
	if r.PresetJSON != "" {
		snap["presetJson"] = r.PresetJSON
	}
	return snap
}

func (r *BattleRoom) broadcastLocked(msg any) {
	if r.TeamA != nil && r.TeamA.conn != nil {
		r.TeamA.sendJSON(msg)
	}
	if r.TeamB != nil && r.TeamB.conn != nil {
		r.TeamB.sendJSON(msg)
	}
}

type Manager struct {
	mu     sync.RWMutex
	rooms  map[string]*BattleRoom // by ID
	byCode map[string]*BattleRoom // by uppercase Code
}

func NewManager() *Manager {
	return &Manager{
		rooms:  make(map[string]*BattleRoom),
		byCode: make(map[string]*BattleRoom),
	}
}

func randomCode(prefix string, length int) string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < length; i++ {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b.WriteByte(chars[n.Int64()])
	}
	return b.String()
}

func (m *Manager) CreateRoom(
	hostID int64,
	hostName, name, mapID, customMapName, customMapJSON, presetName, presetJSON, password string,
	hidden bool,
	serverLimits models.PVPLimits,
	hostLimits *models.PVPLimits,
) *BattleRoom {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := fmt.Sprintf("room-%d-%s", time.Now().UnixMilli(), randomCode("", 4))
	code := randomCode("RM-", 5)
	for m.byCode[code] != nil {
		code = randomCode("RM-", 5)
	}

	if strings.TrimSpace(name) == "" {
		name = hostName + " 的海战房间"
	}
	if strings.TrimSpace(mapID) == "" {
		mapID = "open_ocean"
	}
	effLimits := models.ClampHostLimits(serverLimits, hostLimits)

	rm := &BattleRoom{
		ID:            id,
		Code:          code,
		Name:          strings.TrimSpace(name),
		MapID:         mapID,
		CustomMapName: strings.TrimSpace(customMapName),
		CustomMapJSON: strings.TrimSpace(customMapJSON),
		PresetName:    strings.TrimSpace(presetName),
		PresetJSON:    strings.TrimSpace(presetJSON),
		HasPassword:   strings.TrimSpace(password) != "",
		password:      strings.TrimSpace(password),
		Hidden:        hidden,
		Status:        "waiting",
		HostUserID:    hostID,
		HostName:      hostName,
		Limits:        effLimits,
		TeamA: &PlayerSlot{
			UserID:   hostID,
			Username: hostName,
			Fleet:    "teamA",
			Roster:   []string{"bismarck", "prinz_eugen"},
		},
		BattleSeed: time.Now().UnixNano() % 100000000,
		CreatedAt:  time.Now().UTC(),
	}
	m.rooms[rm.ID] = rm
	m.byCode[rm.Code] = rm
	return rm
}

func (m *Manager) ListRooms(includeHidden bool) []RoomSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]RoomSummary, 0, len(m.rooms))
	for _, r := range m.rooms {
		s := r.Summary()
		if !includeHidden && s.Hidden {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.rooms)
}

func (m *Manager) GetByID(id string) *BattleRoom {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rooms[id]
}

func (m *Manager) GetByCode(code string) *BattleRoom {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.byCode[strings.ToUpper(strings.TrimSpace(code))]
}

func (m *Manager) JoinRoom(roomID, password string, userID int64, username string) (*BattleRoom, string, error) {
	rm := m.GetByID(roomID)
	if rm == nil {
		return nil, "", ErrRoomNotFound
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()

	// Re-entering existing seat
	if rm.TeamA != nil && rm.TeamA.UserID == userID {
		return rm, "teamA", nil
	}
	if rm.TeamB != nil && rm.TeamB.UserID == userID {
		return rm, "teamB", nil
	}

	if rm.HasPassword && rm.password != strings.TrimSpace(password) {
		return nil, "", ErrWrongPass
	}
	if rm.TeamB != nil {
		return nil, "", ErrRoomFull
	}

	rm.TeamB = &PlayerSlot{
		UserID:   userID,
		Username: username,
		Fleet:    "teamB",
		Roster:   []string{"hood", "helena"},
	}
	rm.broadcastLocked(rm.StateSnapshotLocked())
	return rm, "teamB", nil
}

func (m *Manager) CloseRoom(roomID, reason string) bool {
	m.mu.Lock()
	rm := m.rooms[roomID]
	if rm == nil {
		m.mu.Unlock()
		return false
	}
	delete(m.rooms, rm.ID)
	delete(m.byCode, rm.Code)
	m.mu.Unlock()

	rm.mu.Lock()
	defer rm.mu.Unlock()
	rm.Status = "finished"
	rm.broadcastLocked(map[string]any{
		"type":   "room_closed",
		"reason": reason,
	})
	if rm.TeamA != nil && rm.TeamA.conn != nil {
		_ = rm.TeamA.conn.Close()
		rm.TeamA.conn = nil
	}
	if rm.TeamB != nil && rm.TeamB.conn != nil {
		_ = rm.TeamB.conn.Close()
		rm.TeamB.conn = nil
	}
	return true
}

func (m *Manager) LeaveRoom(roomID string, userID int64) {
	rm := m.GetByID(roomID)
	if rm == nil {
		return
	}
	rm.mu.Lock()
	isHost := rm.TeamA != nil && rm.TeamA.UserID == userID
	isGuest := rm.TeamB != nil && rm.TeamB.UserID == userID
	if isHost {
		rm.mu.Unlock()
		m.CloseRoom(roomID, "房主已离开，房间解散")
		return
	}
	if isGuest {
		if rm.TeamB.conn != nil {
			_ = rm.TeamB.conn.Close()
		}
		rm.TeamB = nil
		if rm.Status != "waiting" {
			rm.Status = "waiting"
		}
		if rm.TeamA != nil {
			rm.TeamA.Ready = false
			rm.TeamA.DeployReady = false
		}
		rm.broadcastLocked(rm.StateSnapshotLocked())
	}
	rm.mu.Unlock()
}

type wsEnvelope struct {
	Type        string                  `json:"type"`
	Roster      []string                `json:"roster,omitempty"`
	Ready       *bool                   `json:"ready,omitempty"`
	Deployments []models.ShipDeployment `json:"deployments,omitempty"`
	DeployReady *bool                   `json:"deployReady,omitempty"`
	Command     json.RawMessage         `json:"command,omitempty"`
	Snapshot    json.RawMessage         `json:"snapshot,omitempty"`
	Text        string                  `json:"text,omitempty"`
}

func (m *Manager) HandleWS(rm *BattleRoom, userID int64, conn *websocket.Conn) {
	conn.SetReadLimit(2 << 20)
	rm.mu.Lock()
	var seat *PlayerSlot
	if rm.TeamA != nil && rm.TeamA.UserID == userID {
		seat = rm.TeamA
	} else if rm.TeamB != nil && rm.TeamB.UserID == userID {
		seat = rm.TeamB
	}
	if seat == nil {
		rm.mu.Unlock()
		_ = conn.WriteJSON(map[string]any{"type": "error", "message": "你不在该对战房间中"})
		_ = conn.Close()
		return
	}
	if seat.conn != nil {
		_ = seat.conn.Close()
	}
	seat.conn = conn
	seat.Connected = true
	rm.broadcastLocked(rm.StateSnapshotLocked())
	rm.mu.Unlock()

	defer func() {
		rm.mu.Lock()
		if seat.conn == conn {
			seat.conn = nil
			seat.Connected = false
			rm.broadcastLocked(rm.StateSnapshotLocked())
		}
		rm.mu.Unlock()
		_ = conn.Close()
	}()

	for {
		var env wsEnvelope
		if err := conn.ReadJSON(&env); err != nil {
			return
		}
		rm.mu.Lock()
		switch env.Type {
		case "update_roster":
			if rm.Status != "waiting" {
				seat.sendJSON(map[string]any{"type": "error", "message": "当前阶段不可修改舰队编成"})
				break
			}
			if err := ValidateFleetAgainstLimits(env.Roster, rm.Limits); err != nil {
				seat.sendJSON(map[string]any{"type": "error", "message": err.Error()})
				break
			}
			seat.Roster = env.Roster
			seat.Ready = false
			rm.broadcastLocked(rm.StateSnapshotLocked())

		case "set_ready":
			if rm.Status != "waiting" || env.Ready == nil {
				break
			}
			if *env.Ready {
				if err := ValidateFleetAgainstLimits(seat.Roster, rm.Limits); err != nil {
					seat.sendJSON(map[string]any{"type": "error", "message": err.Error()})
					break
				}
			}
			seat.Ready = *env.Ready
			if rm.TeamA != nil && rm.TeamB != nil && rm.TeamA.Ready && rm.TeamB.Ready {
				rm.Status = "deploying"
				rm.TeamA.DeployReady = false
				rm.TeamB.DeployReady = false
			}
			rm.broadcastLocked(rm.StateSnapshotLocked())

		case "update_deployment":
			if rm.Status != "deploying" {
				break
			}
			if err := ValidateDeploymentZone(seat.Fleet, env.Deployments); err != nil {
				seat.sendJSON(map[string]any{"type": "error", "message": err.Error()})
				break
			}
			seat.Deployments = env.Deployments
			if env.DeployReady != nil {
				seat.DeployReady = *env.DeployReady
			}
			if rm.TeamA != nil && rm.TeamB != nil && rm.TeamA.DeployReady && rm.TeamB.DeployReady {
				rm.Status = "playing"
				rm.BattleSeed = time.Now().UnixNano() % 100000000
				startMsg := map[string]any{
					"type":             "battle_start",
					"mapId":            rm.MapID,
					"customMapName":    rm.CustomMapName,
					"presetName":       rm.PresetName,
					"battleSeed":       rm.BattleSeed,
					"teamARoster":      rm.TeamA.Roster,
					"teamBRoster":      rm.TeamB.Roster,
					"teamADeployments": rm.TeamA.Deployments,
					"teamBDeployments": rm.TeamB.Deployments,
				}
				if rm.CustomMapJSON != "" {
					startMsg["customMapJson"] = rm.CustomMapJSON
				}
				if rm.PresetJSON != "" {
					startMsg["presetJson"] = rm.PresetJSON
				}
				rm.broadcastLocked(startMsg)
			}
			rm.broadcastLocked(rm.StateSnapshotLocked())

		case "rts_command":
			// Broadcast RTS command with authoritative fleet stamp so players can only command their own fleet!
			rm.broadcastLocked(map[string]any{
				"type":    "rts_command",
				"fleet":   seat.Fleet,
				"sender":  seat.Username,
				"command": env.Command,
			})

		case "state_snapshot":
			// Host (teamA) periodically sends authoritative ship/projectile telemetry snapshot to Guest (teamB)
			if seat.Fleet == "teamA" && rm.TeamB != nil && rm.TeamB.conn != nil {
				rm.TeamB.sendJSON(map[string]any{
					"type":     "state_snapshot",
					"snapshot": env.Snapshot,
				})
			}

		case "chat":
			msg := strings.TrimSpace(env.Text)
			if msg != "" {
				if len(msg) > 240 {
					msg = msg[:240]
				}
				rm.broadcastLocked(map[string]any{
					"type":   "chat",
					"fleet":  seat.Fleet,
					"sender": seat.Username,
					"text":   msg,
				})
			}
		}
		rm.mu.Unlock()
	}
}
