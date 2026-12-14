package main

import (
	"context"
	"database/sql"
	"strconv"
	"time"
	"unicode/utf8"
)

func usageDay() string { return time.Now().UTC().Format(time.DateOnly) }

// This local quota covers web streams only. Modal workspace budgets also
// cover cold starts, idle containers, CLI probes and other workspace usage.
func gpuLimit() int {
	minutes, err := strconv.Atoi(env("MODAL_MONTHLY_MINUTES", "1800"))
	if err != nil || minutes < 0 || minutes > 44640 {
		return 0
	}
	return minutes * 60
}

func (a *app) reserve(uid int64, limit, channels int) (int, bool) {
	return a.reserveStream(uid, limit, channels, false, usageDay())
}

// The current five-second interval already has a daily reservation. Charge
// only Modal on takeover, before opening the proxy connection.
func (a *app) reserveFallback(day string) bool {
	limit := gpuLimit()
	if limit < 5 {
		return false
	}
	r, err := a.db.Exec(`INSERT INTO gpu_usage(month,seconds) VALUES(?,5)
 ON CONFLICT(month) DO UPDATE SET seconds=seconds+5 WHERE seconds+5<=?`, day[:7], limit)
	if err != nil {
		return false
	}
	n, err := r.RowsAffected()
	return err == nil && n == 1
}

// Reserve before forwarding audio. Reset credits preserve actual totals.
func (a *app) reserveStream(uid int64, limit, channels int, gpu bool, day string) (int, bool) {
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
	remaining := limit - used + credit + 5
	if gpu {
		var seconds int
		err = tx.QueryRow(`INSERT INTO gpu_usage(month,seconds) VALUES(?,5)
 ON CONFLICT(month) DO UPDATE SET seconds=seconds+5 RETURNING seconds`, day[:7]).Scan(&seconds)
		if err != nil {
			return 0, false
		}
		left := gpuLimit() - seconds
		if left < 0 {
			return -1, false
		}
		remaining = min(remaining, left+5)
	}
	return remaining, tx.Commit() == nil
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
