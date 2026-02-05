package main

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func openDB() (*sql.DB, error) {
	dbPath := filepath.Join(os.Getenv("APPDATA"), "Fshare", "fshare.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`
        CREATE TABLE IF NOT EXISTS links(
            id TEXT PRIMARY KEY,
            path TEXT NOT NULL,
            mime TEXT,
            created_at INTEGER,
            hits INTEGER DEFAULT 0
        );
    `)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func handleShare(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("invalid file")
	}

	db, err := openDB()
	if err != nil {
		return "", err
	}
	defer db.Close()

	id := generateID()
	mimeType := mime.TypeByExtension(filepath.Ext(path))

	_, err = db.Exec(
		`INSERT INTO links(id, path, mime, created_at) VALUES(?,?,?,?)`,
		id, path, mimeType, time.Now().Unix(),
	)
	if err != nil {
		return "", err
	}

	// Read hostname from config
	configFile := filepath.Join(os.Getenv("APPDATA"), "Fshare", "tunnel.txt")
	data, err := os.ReadFile(configFile)
	if err != nil {
		return "http://localhost:8080/" + id, nil
	}

	config := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			config[parts[0]] = strings.TrimSpace(parts[1])
		}
	}

	hostname := config["hostname"]
	if hostname == "" {
		return "http://localhost:8080/" + id, nil
	}

	return "https://" + hostname + "/" + id, nil
}

func generateID() string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 8)
	for i := range b {
		var randByte [1]byte
		for {
			if _, err := rand.Read(randByte[:]); err != nil {
				continue
			}
			if int(randByte[0]) < len(charset) {
				b[i] = charset[randByte[0]%byte(len(charset))]
				break
			}
		}
	}
	return string(b)
}
