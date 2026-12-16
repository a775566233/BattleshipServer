package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"BattleshipServer/internal/models"
	"BattleshipServer/internal/room"

	"github.com/gorilla/websocket"
)

var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type createRoomReq struct {
	Name          string            `json:"name"`
	MapID         string            `json:"mapId"`
	CustomMapName string            `json:"customMapName"`
	CustomMapJSON string            `json:"customMapJson"`
	PresetName    string            `json:"presetName"`
	PresetJSON    string            `json:"presetJson"`
	Password      string            `json:"password"`
	Hidden        bool              `json:"hidden"`
	HostLimits    *models.PVPLimits `json:"hostLimits"`
}

func (s *Server) handleGetPVPLimits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"limits": s.Store.GetPVPLimits(),
	})
}

func (s *Server) handleRoomsRoot(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// Public room list excludes hidden rooms (hidden rooms can only be found by exact room code!)
		writeJSON(w, http.StatusOK, map[string]any{
			"rooms":        s.Rooms.ListRooms(false),
			"serverLimits": s.Store.GetPVPLimits(),
		})

	case http.MethodPost:
		s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
			u := currentUser(r)
			var req createRoomReq
			if err := decodeJSON(r, &req); err != nil {
				writeError(w, http.StatusBadRequest, "创建房间参数错误")
				return
			}
			customMapJSON := strings.TrimSpace(req.CustomMapJSON)
			customMapName := strings.TrimSpace(req.CustomMapName)
			if req.MapID == "sandbox" {
				if customMapJSON == "" {
					writeError(w, http.StatusBadRequest, "使用自定义地图创建房间时缺少地图数据")
					return
				}
				if len(customMapJSON) > 1<<20 {
					writeError(w, http.StatusBadRequest, "自定义地图数据过大（上限 1MB）")
					return
				}
				if !json.Valid([]byte(customMapJSON)) {
					writeError(w, http.StatusBadRequest, "自定义地图数据格式无效")
					return
				}
				if customMapName == "" {
					var meta struct {
						Name string `json:"name"`
					}
					_ = json.Unmarshal([]byte(customMapJSON), &meta)
					if strings.TrimSpace(meta.Name) != "" {
						customMapName = strings.TrimSpace(meta.Name)
					} else {
						customMapName = "自定义沙盒地图"
					}
				}
			} else {
				customMapJSON = ""
				customMapName = ""
			}
			presetJSON := strings.TrimSpace(req.PresetJSON)
			presetName := strings.TrimSpace(req.PresetName)
			if presetJSON != "" {
				if len(presetJSON) > 256<<10 {
					writeError(w, http.StatusBadRequest, "战场预设数据过大")
					return
				}
				if !json.Valid([]byte(presetJSON)) {
					writeError(w, http.StatusBadRequest, "战场预设数据格式无效")
					return
				}
				if presetName == "" {
					presetName = "自定义预设"
				}
			}
			srvLimits := s.Store.GetPVPLimits()
			rm := s.Rooms.CreateRoom(u.ID, u.Username, req.Name, req.MapID, customMapName, customMapJSON, presetName, presetJSON, req.Password, req.Hidden, srvLimits, req.HostLimits)
			writeJSON(w, http.StatusCreated, map[string]any{
				"room":  rm.Summary(),
				"fleet": "teamA",
			})
		})(w, r)

	default:
		writeError(w, http.StatusMethodNotAllowed, "不支持的方法")
	}
}

func (s *Server) handleRoomByCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	code := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/rooms/by-code/"))
	rm := s.Rooms.GetByCode(code)
	if rm == nil {
		writeError(w, http.StatusNotFound, "未找到该房间码对应的对战房间")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"room": rm.Summary(),
	})
}

func (s *Server) handleRoomAction(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	rest := strings.TrimPrefix(r.URL.Path, "/api/rooms/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		writeError(w, http.StatusBadRequest, "无效的房间操作路径")
		return
	}
	roomID := parts[0]
	action := parts[1]

	switch action {
	case "join":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		_ = decodeJSON(r, &body)
		rm, fleet, err := s.Rooms.JoinRoom(roomID, body.Password, u.ID, u.Username)
		if err != nil {
			if errors.Is(err, room.ErrRoomNotFound) {
				writeError(w, http.StatusNotFound, err.Error())
			} else if errors.Is(err, room.ErrWrongPass) {
				writeError(w, http.StatusForbidden, err.Error())
			} else {
				writeError(w, http.StatusConflict, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"room":  rm.Summary(),
			"fleet": fleet,
		})

	case "leave":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
			return
		}
		s.Rooms.LeaveRoom(roomID, u.ID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusNotFound, "未知操作")
	}
}

func (s *Server) handleRoomWS(w http.ResponseWriter, r *http.Request) {
	u, err := s.extractUser(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "WebSocket 鉴权失败，请先登录")
		return
	}
	roomID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/ws/rooms/"))
	rm := s.Rooms.GetByID(roomID)
	if rm == nil {
		writeError(w, http.StatusNotFound, "对战房间不存在")
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.Rooms.HandleWS(rm, u.ID, conn)
}
