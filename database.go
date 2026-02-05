package main

import (
	"crypto/rand"
	"database/sql"
	"os"
	"path/filepath"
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
