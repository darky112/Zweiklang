package main

import (
	"context"
	"database/sql"
	"time"
	"unicode/utf8"
)

func usageDay() string { return time.Now().UTC().Format(time.DateOnly) }

// Reserve before forwarding audio. Reset credits preserve actual totals.
func (a *app) reserve(uid int64, limit, channels int) (int, bool) {
	day := usageDay()
	tx, err := a.db.Begin()
	if err != nil {
		return 0, false
	}
	defer tx.Rollback()
	var credit, used int
	err = tx.QueryRow(`INSERT INTO meters(uid,day,audio) VALUES(?,?,?)
ON CONFLICT(uid,day) DO UPDATE SET audio=audio+excluded.audio RETURNING credited`, uid, day, 5*channels).Scan(&credit)
	if err != nil {
		return 0, false
	}
	err = tx.QueryRow(`INSERT INTO usage VALUES(?,?,5)
ON CONFLICT(uid,day) DO UPDATE SET seconds=seconds+5 RETURNING seconds`, uid, day).Scan(&used)
	if err != nil || used-credit > limit {
		return 0, false
	}
	return limit - used + credit + 5, tx.Commit() == nil
}

type usageTranslator struct {
	Translator
	db  *sql.DB
	uid int64
}

func (t usageTranslator) Translate(ctx context.Context, src, dst, original string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	day := usageDay()
	text, err := t.Translator.Translate(ctx, src, dst, original)
	// Count submitted characters including retries. No text goes into SQLite.
	_, _ = t.db.Exec(`INSERT INTO meters(uid,day,chars) SELECT id,?,? FROM users WHERE id=?
ON CONFLICT(uid,day) DO UPDATE SET chars=chars+excluded.chars`, day, utf8.RuneCountInString(original), t.uid)
	return text, err
}
