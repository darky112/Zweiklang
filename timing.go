package main

import (
	"database/sql"
	"slices"
	"sync"
	"time"
)

// Index by position in the exact PCM stream sent for recognition. Wall-clock
// offsets from connection start would include setup, stalls and network jitter.
const frameUS int64 = 20000
const lookaheadUS int64 = 400000 // separator/worker.py: 6400 samples at 16 kHz
type stamp struct {
	at   time.Time
	seat int
	name string
}
type frameClock struct {
	mu    sync.Mutex
	count int64
	ring  [3000]stamp // last minute, metadata only
}

func (c *frameClock) mark(at time.Time, id int, name string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.ring[c.count%int64(len(c.ring))] = stamp{at, id, name}
	c.count++
	c.mu.Unlock()
}

// The separator prepends 400 ms of silence. Undo that shift before looking
// up the input frame, independently of batching and inference time.
func (c *frameClock) lookup(e event) (time.Time, string) {
	start, end := max(e.Start, e.wordStart), e.wordEnd
	if e.Track != 0 {
		start -= lookaheadUS
		end -= lookaheadUS
	}
	if end <= 0 || end <= start {
		return time.Time{}, ""
	}
	first, last := max(start, 0)/frameUS, (end-1)/frameUS
	c.mu.Lock()
	defer c.mu.Unlock()
	n := int64(len(c.ring))
	if last >= c.count || last < c.count-n {
		return time.Time{}, ""
	}
	at := c.ring[last%n].at
	if first < c.count-n {
		return at, ""
	}
	// Require a clear majority over the whole interval, including silence.
	votes := map[int]int64{}
	for i := first; i <= last; i++ {
		f := c.ring[i%n]
		if f.seat == 0 {
			continue
		}
		votes[f.seat]++
		if votes[f.seat]*3 >= 2*(last-first+1) {
			return at, f.name
		}
	}
	return at, ""
}

type performance struct {
	ID, Mode, Pause, Total, Failed, Unknown, Fast, Median, P90, Average int
}
type measurement struct {
	performance
	samples []int
	sumMS   int64
}

func (m *measurement) observe(s *segment, msg message, now time.Time) {
	if s.counted {
		return
	}
	if msg.Failed || msg.Lang == "" || msg.Lang != s.Lang {
		s.counted = true
		return
	}
	if msg.Translation == "" {
		return
	}
	s.counted = true
	if s.origin.IsZero() || now.Before(s.origin) {
		m.Unknown++
		return
	}
	ms := int((now.Sub(s.origin) + time.Millisecond - 1) / time.Millisecond)
	// Each stable update sends a report. Keep reads constant time even
	// when a long conversation has accumulated thousands of samples.
	i, _ := slices.BinarySearch(m.samples, ms)
	m.samples = slices.Insert(m.samples, i, ms)
	m.sumMS += int64(ms)
	if ms <= 3000 {
		m.Fast++
	}
}
func (m *measurement) summary() performance {
	p := m.performance
	p.Failed = p.Total - len(m.samples) - p.Unknown // includes pending at stream end
	p.Average, p.Median, p.P90 = -1, -1, -1
	if n := len(m.samples); n > 0 {
		p.Average = int(m.sumMS / int64(n))
	}
	// Failures sort after measurable successes. Use nearest rank for P90.
	if p.Total > 0 {
		if mid := p.Total / 2; mid < len(m.samples) {
			p.Median = (m.samples[(p.Total-1)/2] + m.samples[mid] + 1) / 2
		}
		if k := (9*p.Total + 9) / 10; k <= len(m.samples) {
			p.P90 = m.samples[k-1]
		}
	}
	return p
}
func (p performance) Percent() float64 { return 100 * float64(p.Fast) / float64(p.Total) }

func (m *measurement) save(db *sql.DB) error {
	if m.Total == 0 {
		return nil
	}
	p := m.summary()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO performance(mode,pause,total,failed,unknown,fast,median,p90,average) VALUES(?,?,?,?,?,?,?,?,?)", p.Mode, p.Pause, p.Total, p.Failed, p.Unknown, p.Fast, p.Median, p.P90, p.Average)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM performance WHERE id <= (SELECT max(id)-20 FROM performance)"); err != nil {
		return err
	}
	return tx.Commit()
}
func (v *adminView) loadPerformance(db *sql.DB) error {
	rows, err := db.Query("SELECT id,mode,pause,total,failed,unknown,fast,median,p90,average FROM performance ORDER BY id DESC LIMIT 20")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p performance
		if err := rows.Scan(&p.ID, &p.Mode, &p.Pause, &p.Total, &p.Failed, &p.Unknown, &p.Fast, &p.Median, &p.P90, &p.Average); err != nil {
			return err
		}
		v.Reports = append(v.Reports, p)
	}
	return rows.Err()
}
