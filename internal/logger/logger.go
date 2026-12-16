package logger

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	ID       int64  `json:"id"`
	Time     string `json:"time"`
	Level    string `json:"level"`    // "INFO" | "WARN" | "ERROR"
	Category string `json:"category"` // "smtp" | "auth" | "system" | "pvp"
	Summary  string `json:"summary"`
	Detail   string `json:"detail,omitempty"`
}

const maxEntries = 300

var (
	mu      sync.RWMutex
	entries = make([]Entry, 0, maxEntries)
	nextID  int64
	logFile *os.File
)

// InitFile opens an append-only log file (e.g. ./data/server.log) so logs are also persisted on disk.
func InitFile(path string) error {
	mu.Lock()
	defer mu.Unlock()
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0755)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	logFile = f
	return nil
}

func Record(level, category, summary, detail string) Entry {
	level = strings.ToUpper(strings.TrimSpace(level))
	if level == "" {
		level = "INFO"
	}
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "" {
		category = "system"
	}
	now := time.Now()
	ts := now.Format("2006-01-02 15:04:05")

	mu.Lock()
	nextID++
	e := Entry{
		ID:       nextID,
		Time:     ts,
		Level:    level,
		Category: category,
		Summary:  summary,
		Detail:   detail,
	}
	if len(entries) >= maxEntries {
		copy(entries, entries[1:])
		entries[len(entries)-1] = e
	} else {
		entries = append(entries, e)
	}
	f := logFile
	mu.Unlock()

	// Write to stdout logger
	line := fmt.Sprintf("[%s][%s] %s", level, strings.ToUpper(category), summary)
	if detail != "" {
		log.Printf("%s\n%s", line, detail)
	} else {
		log.Printf("%s", line)
	}

	// Write to ./data/server.log if initialized
	if f != nil {
		mu.Lock()
		if logFile != nil {
			_, _ = fmt.Fprintf(logFile, "%s %s\n", ts, line)
			if detail != "" {
				for _, dl := range strings.Split(detail, "\n") {
					_, _ = fmt.Fprintf(logFile, "    %s\n", dl)
				}
			}
		}
		mu.Unlock()
	}

	return e
}

func Info(category, summary, detail string) Entry {
	return Record("INFO", category, summary, detail)
}

func Warn(category, summary, detail string) Entry {
	return Record("WARN", category, summary, detail)
}

func Error(category, summary, detail string) Entry {
	return Record("ERROR", category, summary, detail)
}

// List returns newest-first entries optionally filtered by category.
func List(category string, limit int) []Entry {
	cat := strings.ToLower(strings.TrimSpace(category))
	if limit <= 0 || limit > maxEntries {
		limit = 100
	}

	mu.RLock()
	defer mu.RUnlock()

	out := make([]Entry, 0, limit)
	for i := len(entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := entries[i]
		if cat != "" && cat != "all" && e.Category != cat {
			continue
		}
		out = append(out, e)
	}
	return out
}

func Clear(category string) {
	cat := strings.ToLower(strings.TrimSpace(category))
	mu.Lock()
	defer mu.Unlock()
	if cat == "" || cat == "all" {
		entries = entries[:0]
		return
	}
	kept := entries[:0]
	for _, e := range entries {
		if e.Category != cat {
			kept = append(kept, e)
		}
	}
	entries = kept
}
