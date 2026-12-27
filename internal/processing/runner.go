// Package processing owns scheduling; adapters only perform one bounded unit of work.
package processing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type Result struct {
	CheckedAt         string          `json:"checked_at,omitempty"`
	ErrorCode         string          `json:"error_code,omitempty"`
	Receipt           json.RawMessage `json:"receipt,omitempty"`
	Checkpoint        json.RawMessage `json:"checkpoint,omitempty"`
	Changed           int             `json:"changed"`
	Detail            string          `json:"detail,omitempty"`
	Status            string          `json:"status,omitempty"`
	RetryAfter        int             `json:"retry_after,omitempty"`
	EffectiveInterval int             `json:"effective_interval,omitempty"`
	More              bool            `json:"more,omitempty"`
	Artifacts         []Artifact      `json:"artifacts,omitempty"`
}
type Artifact struct {
	ID          string          `json:"id"`
	Processor   string          `json:"processor"`
	Fingerprint string          `json:"fingerprint"`
	Value       json.RawMessage `json:"value"`
}
type Handler func(context.Context, json.RawMessage) (Result, error)
type Definition struct {
	ID       string        `json:"id"`
	Label    string        `json:"label"`
	Kind     string        `json:"kind"`
	Group    string        `json:"group"`
	Interval time.Duration `json:"-"`
	Timeout  time.Duration `json:"-"`
	Run      Handler       `json:"-"`
}
type Job struct {
	Freshness     string `json:"freshness,omitempty"`
	CheckedAt     string `json:"checked_at,omitempty"`
	ChangedAt     string `json:"changed_at,omitempty"`
	ID            string `json:"id"`
	Label         string `json:"label"`
	Kind          string `json:"kind"`
	State         string `json:"state"`
	LastAttempt   string `json:"last_attempt"`
	LastSuccess   string `json:"last_success"`
	Detail        string `json:"detail"`
	Progress      int    `json:"progress"`
	DailyLimit    int    `json:"daily_limit"`
	NextAttempt   int64  `json:"next_attempt"`
	Paused        bool   `json:"paused"`
	ExecutionHost string `json:"execution_host"`
}
type Settings struct {
	Interval   int    `json:"interval,omitempty"`
	Paused     bool   `json:"paused"`
	Host       string `json:"host,omitempty"`
	DailyLimit int    `json:"daily_limit"`
}
type Runner struct {
	Completed   func(context.Context, string, Result) error
	DB          *sql.DB
	Host        string
	Definitions []Definition
	Settings    func(context.Context, string) Settings
	Eligible    func(context.Context, Definition, Settings) (bool, string)
	Publish     func(context.Context, Artifact) error
	Changed     func(context.Context)
	mu          sync.Mutex
	running     map[string]string
	wg          sync.WaitGroup
}

func (r *Runner) Definition(id string) (Definition, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.Definitions {
		if d.ID == id {
			return d, true
		}
	}
	return Definition{}, false
}

func (r *Runner) definitionsSnapshot() []Definition {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Definition, len(r.Definitions))
	copy(out, r.Definitions)
	return out
}

func (r *Runner) Register(ctx context.Context, d Definition) error {
	if d.ID == "" || d.Run == nil {
		return errors.New("worker needs identity and handler")
	}
	if d.Interval <= 0 {
		d.Interval = 15 * time.Second
	}
	if d.Timeout <= 0 {
		d.Timeout = 2 * time.Minute
	}
	if d.Group == "" {
		d.Group = "live"
	}
	r.mu.Lock()
	for _, old := range r.Definitions {
		if old.ID == d.ID {
			r.mu.Unlock()
			return fmt.Errorf("duplicate worker %s", d.ID)
		}
	}
	r.mu.Unlock()
	_, err := r.DB.ExecContext(ctx, "INSERT INTO processing_jobs(id,label,kind) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET label=excluded.label,kind=excluded.kind", d.ID, d.Label, d.Kind)
	if err == nil {
		r.mu.Lock()
		r.Definitions = append(r.Definitions, d)
		r.mu.Unlock()
	}
	return err
}

// SyncCollectors replaces all dynamic collect:* worker definitions and removes stale collector rows.
func (r *Runner) SyncCollectors(ctx context.Context, defs []Definition) error {
	next := make([]Definition, 0, len(defs))
	activeIDs := map[string]bool{}
	for _, d := range defs {
		if d.ID == "" || d.Run == nil {
			return errors.New("worker needs identity and handler")
		}
		if d.Interval <= 0 {
			d.Interval = 15 * time.Second
		}
		if d.Timeout <= 0 {
			d.Timeout = 2 * time.Minute
		}
		if d.Group == "" {
			d.Group = "live"
		}
		if activeIDs[d.ID] {
			return fmt.Errorf("duplicate worker %s", d.ID)
		}
		activeIDs[d.ID] = true
		if _, err := r.DB.ExecContext(ctx, "INSERT INTO processing_jobs(id,label,kind) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET label=excluded.label,kind=excluded.kind", d.ID, d.Label, d.Kind); err != nil {
			return err
		}
		next = append(next, d)
	}

	r.mu.Lock()
	kept := make([]Definition, 0, len(r.Definitions)+len(next))
	for _, existing := range r.Definitions {
		if !strings.HasPrefix(existing.ID, "collect:") {
			kept = append(kept, existing)
		}
	}
	kept = append(kept, next...)
	r.Definitions = kept
	r.mu.Unlock()

	rows, err := r.DB.QueryContext(ctx, "SELECT id FROM processing_jobs WHERE id LIKE 'collect:%'")
	if err != nil {
		return err
	}
	stale := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && !activeIDs[id] {
			stale = append(stale, id)
		}
	}
	rows.Close()
	for _, id := range stale {
		if _, err := r.DB.ExecContext(ctx, "DELETE FROM processing_jobs WHERE id=? AND state!='running'", id); err != nil {
			return err
		}
	}
	return nil
}
func (r *Runner) Run(ctx context.Context) {
	r.mu.Lock()
	r.running = map[string]string{}
	r.mu.Unlock()
	// The service lock guarantees that abandoned claims belong to the dead process.
	r.DB.ExecContext(ctx, "UPDATE processing_jobs SET state='queued',detail='Resuming interrupted work' WHERE state='running'")
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	defer r.wg.Wait()
	for {
		r.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (r *Runner) tick(ctx context.Context) {
	capacities := map[string]int{"live": 2, "inventory": 1, "browser": 1, "derived": 1, "inference": 1, "summary": 1, "maintenance": 1}
	definitions := map[string]Definition{}
	for _, d := range r.definitionsSnapshot() {
		definitions[d.ID] = d
	}
	rows, err := r.DB.QueryContext(ctx, "SELECT id FROM processing_jobs WHERE paused=0 AND state!='running' AND due<=? ORDER BY due,last_attempt,id", time.Now().Unix())
	if err != nil {
		return
	}
	ready := []Definition{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			if d, ok := definitions[id]; ok {
				ready = append(ready, d)
			}
		}
	}
	rows.Close()
	for _, d := range ready {
		if ctx.Err() != nil {
			return
		}
		// Check capacity before loading preferences or opening a source archive.
		r.mu.Lock()
		occupied := 0
		for _, group := range r.running {
			if group == d.Group {
				occupied++
			}
		}
		cap := capacities[d.Group]
		if cap == 0 {
			cap = 1
		}
		_, active := r.running[d.ID]
		r.mu.Unlock()
		if active || occupied >= cap {
			continue
		}
		s := Settings{}
		if r.Settings != nil {
			s = r.Settings(ctx, d.ID)
		}
		if s.Paused {
			continue
		}
		if r.Eligible != nil {
			if ok, reason := r.Eligible(ctx, d, s); !ok {
				// Replicas and jobs assigned elsewhere can stay ineligible indefinitely.
				// Recheck ownership at the shortest collector interval, not every tick.
				r.DB.ExecContext(ctx, "UPDATE processing_jobs SET state='waiting',detail=?,due=? WHERE id=? AND state!='running' AND due<=?", reason, time.Now().Add(15*time.Second).Unix(), d.ID, time.Now().Unix())
				continue
			}
		}
		var raw string
		err := r.DB.QueryRowContext(ctx, "UPDATE processing_jobs SET state='running',last_attempt=?,attempts=attempts+1 WHERE id=? AND paused=0 AND due<=? AND state!='running' RETURNING checkpoint", time.Now().UTC().Format(time.RFC3339Nano), d.ID, time.Now().Unix()).Scan(&raw)
		if err != nil {
			continue
		}
		r.mu.Lock()
		r.running[d.ID] = d.Group
		r.mu.Unlock()
		r.wg.Add(1)
		go func(d Definition, checkpoint string) {
			defer r.wg.Done()
			defer func() { r.mu.Lock(); delete(r.running, d.ID); r.mu.Unlock() }()
			r.execute(ctx, d, json.RawMessage(checkpoint))
		}(d, raw)
	}
}
func (r *Runner) execute(ctx context.Context, d Definition, checkpoint json.RawMessage) {
	work, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	result, err := d.Run(work, checkpoint)
	if err == nil && r.Publish != nil {
		for _, artifact := range result.Artifacts {
			if err = r.Publish(work, artifact); err != nil {
				break
			}
		}
	}
	accepted := result.Status == "" || result.Status == "ok" || result.Status == "partial"
	if err == nil && accepted && r.Completed != nil {
		if result.Status == "partial" {
			result.CheckedAt = ""
		}
		err = r.Completed(work, d.ID, result)
	}
	if ctx.Err() != nil {
		return
	}
	state, detail := "idle", result.Detail
	delay := d.Interval
	if r.Settings != nil {
		if interval := r.Settings(ctx, d.ID).Interval; interval > 0 {
			delay = time.Duration(interval) * time.Second
		}
	}
	if time.Duration(result.EffectiveInterval)*time.Second > delay {
		delay = time.Duration(result.EffectiveInterval) * time.Second
	}
	success := err == nil && accepted
	if !success {
		state = result.Status
		if err != nil {
			state = "error"
			detail = err.Error()
		}
		var attempts int
		r.DB.QueryRowContext(ctx, "SELECT attempts FROM processing_jobs WHERE id=?", d.ID).Scan(&attempts)
		delay = time.Duration(min(900, 30*(1<<min(attempts, 7)))) * time.Second
		if result.RetryAfter > 0 && time.Duration(result.RetryAfter)*time.Second > delay {
			delay = time.Duration(result.RetryAfter) * time.Second
		}
	} else if result.More {
		state = "queued"
		delay = time.Second
	} else if result.Status == "partial" {
		state = "partial"
	}
	if len(detail) > 500 {
		detail = detail[:500]
	}
	if success {
		if len(result.Checkpoint) == 0 {
			result.Checkpoint = checkpoint
		}
		r.DB.ExecContext(ctx, "UPDATE processing_jobs SET checkpoint=?,state=?,detail=?,progress=progress+?,last_success=?,attempts=0,due=? WHERE id=?", string(result.Checkpoint), state, detail, result.Changed, time.Now().UTC().Format(time.RFC3339Nano), time.Now().Add(delay).Unix(), d.ID)
	} else {
		r.DB.ExecContext(ctx, "UPDATE processing_jobs SET state=?,detail=?,due=? WHERE id=?", state, detail, time.Now().Add(delay).Unix(), d.ID)
	}
	if r.Changed != nil && (result.Changed > 0 || !success) {
		r.Changed(ctx)
	}
}
func (r *Runner) List(ctx context.Context) ([]Job, error) {
	rows, err := r.DB.QueryContext(ctx, "SELECT id,label,kind,state,last_attempt,last_success,detail,progress,paused,due FROM processing_jobs ORDER BY kind,label")
	if err != nil {
		return nil, err
	}
	jobs := []Job{}
	for rows.Next() {
		var j Job
		if err = rows.Scan(&j.ID, &j.Label, &j.Kind, &j.State, &j.LastAttempt, &j.LastSuccess, &j.Detail, &j.Progress, &j.Paused, &j.NextAttempt); err != nil {
			rows.Close()
			return nil, err
		}
		jobs = append(jobs, j)
	}
	err = rows.Err()
	rows.Close()
	for i := range jobs {
		j := &jobs[i]
		j.ExecutionHost = r.Host
		if r.Settings != nil {
			s := r.Settings(ctx, j.ID)
			j.Paused = j.Paused || s.Paused
			j.DailyLimit = s.DailyLimit
			if s.Host != "" {
				j.ExecutionHost = s.Host
			}
		}
		if j.Paused && j.State != "running" {
			j.State = "paused"
		}
	}
	return jobs, err
}
func (r *Runner) Retry(ctx context.Context, id string) error {
	result, err := r.DB.ExecContext(ctx, "UPDATE processing_jobs SET due=CASE WHEN (kind!='local' AND state IN ('waiting','connection-required')) OR id LIKE 'collect:%' THEN due ELSE 0 END WHERE id=? AND state!='running'", id)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return errors.New("worker unavailable or already running")
	}
	return nil
}
func (r *Runner) Wait() { r.wg.Wait() }
