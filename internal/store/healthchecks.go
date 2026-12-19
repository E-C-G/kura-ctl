package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Liens poste–check healthchecks (EVO-05).
const (
	HCLinkAuto   = "automatique" // check au nom du bucket, lié au relevé
	HCLinkManual = "manuel"      // choisi sur la page du poste
	HCUnlinked   = "délié"       // délié à la main : pas de lien automatique
)

// HCMissing : état d'un check lié qui n'est plus dans la réponse de l'API.
const HCMissing = "missing"

// ErrHCTaken : le check est déjà lié à un autre poste.
var ErrHCTaken = errors.New("ce check est déjà lié à un autre poste")

// HCLink est le lien d'un poste avec son check. UniqueKey vide : délié à la main.
type HCLink struct {
	Bucket    string
	UniqueKey string
	How       string
	LinkedAt  time.Time
}

// HCLinks renvoie les liens, par bucket.
func (s *Store) HCLinks(ctx context.Context) (map[string]HCLink, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bucket, COALESCE(unique_key, ''), how, linked_at FROM hc_links`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]HCLink{}
	for rows.Next() {
		var l HCLink
		var at string
		if err := rows.Scan(&l.Bucket, &l.UniqueKey, &l.How, &at); err != nil {
			return nil, err
		}
		l.LinkedAt = parseTS(at)
		out[l.Bucket] = l
	}
	return out, rows.Err()
}

// LinkHC lie le check uniqueKey au poste du bucket (how : HCLinkAuto ou HCLinkManual),
// en remplaçant son lien précédent. ErrHCTaken si le check est lié à un autre poste.
func (s *Store) LinkHC(ctx context.Context, bucket, uniqueKey, how string) error {
	if uniqueKey == "" {
		return errors.New("check sans unique_key")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var other string
	err = tx.QueryRowContext(ctx, `SELECT bucket FROM hc_links WHERE unique_key = ? AND bucket <> ?`, uniqueKey, bucket).Scan(&other)
	switch {
	case err == nil:
		return ErrHCTaken
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hc_links (bucket, unique_key, how, linked_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(bucket) DO UPDATE SET unique_key = excluded.unique_key, how = excluded.how, linked_at = excluded.linked_at`,
		bucket, uniqueKey, how, ts(s.now())); err != nil {
		return err
	}
	// L'état relevé d'un autre check ne vaut plus pour ce poste.
	if _, err := tx.ExecContext(ctx, `DELETE FROM hc_state WHERE bucket = ? AND unique_key <> ?`, bucket, uniqueKey); err != nil {
		return err
	}
	return tx.Commit()
}

// UnlinkHC délie le poste de son check ; il ne sera plus lié automatiquement.
func (s *Store) UnlinkHC(ctx context.Context, bucket string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO hc_links (bucket, unique_key, how, linked_at) VALUES (?, NULL, ?, ?)
		ON CONFLICT(bucket) DO UPDATE SET unique_key = NULL, how = excluded.how, linked_at = excluded.linked_at`,
		bucket, HCUnlinked, ts(s.now())); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hc_state WHERE bucket = ?`, bucket); err != nil {
		return err
	}
	return tx.Commit()
}

// HCState est le dernier état relevé du check d'un poste.
type HCState struct {
	Bucket    string
	UniqueKey string
	Name      string
	Slug      string
	Status    string // new, up, grace, down, paused ; HCMissing : check introuvable
	Started   bool
	LastPing  time.Time
	NextPing  time.Time
	Timeout   int
	Schedule  string
	TZ        string
	Grace     int
	ReadAt    time.Time
}

func nullTS(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return ts(t)
}

// SaveHCStates enregistre les états relevés (un par poste lié), en remplaçant les précédents.
func (s *Store) SaveHCStates(ctx context.Context, states []HCState) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, h := range states {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hc_state (bucket, unique_key, name, slug, status, started, last_ping, next_ping,
			timeout, schedule, tz, grace, read_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(bucket) DO UPDATE SET unique_key = excluded.unique_key, name = excluded.name, slug = excluded.slug,
			status = excluded.status, started = excluded.started, last_ping = excluded.last_ping, next_ping = excluded.next_ping,
			timeout = excluded.timeout, schedule = excluded.schedule, tz = excluded.tz, grace = excluded.grace, read_at = excluded.read_at`,
			h.Bucket, h.UniqueKey, h.Name, h.Slug, h.Status, h.Started, nullTS(h.LastPing), nullTS(h.NextPing),
			h.Timeout, h.Schedule, h.TZ, h.Grace, ts(h.ReadAt)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HCStates renvoie les derniers états relevés, par bucket.
func (s *Store) HCStates(ctx context.Context) (map[string]HCState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bucket, unique_key, name, slug, status, started, COALESCE(last_ping, ''),
		COALESCE(next_ping, ''), timeout, schedule, tz, grace, read_at FROM hc_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]HCState{}
	for rows.Next() {
		var h HCState
		var last, next, read string
		if err := rows.Scan(&h.Bucket, &h.UniqueKey, &h.Name, &h.Slug, &h.Status, &h.Started, &last, &next,
			&h.Timeout, &h.Schedule, &h.TZ, &h.Grace, &read); err != nil {
			return nil, err
		}
		if last != "" {
			h.LastPing = parseTS(last)
		}
		if next != "" {
			h.NextPing = parseTS(next)
		}
		h.ReadAt = parseTS(read)
		out[h.Bucket] = h
	}
	return out, rows.Err()
}

// HCFlip est un changement d'état d'un check : passage à up (Up) ou à down.
type HCFlip struct {
	At time.Time
	Up bool
}

// AddHCFlips ajoute les changements d'état relevés pour un poste ; ceux déjà connus
// sont ignorés. Renvoie le nombre de nouveaux.
func (s *Store) AddHCFlips(ctx context.Context, bucket string, flips []HCFlip) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, f := range flips {
		res, err := tx.ExecContext(ctx, `INSERT INTO hc_flips (bucket, at, up) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			bucket, ts(f.At), f.Up)
		if err != nil {
			return 0, err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			n++
		}
	}
	return n, tx.Commit()
}

// HCFlips renvoie les changements d'état d'un poste depuis from (zéro : tous), le plus
// récent d'abord ; limit 0 : sans limite.
func (s *Store) HCFlips(ctx context.Context, bucket string, from time.Time, limit int) ([]HCFlip, error) {
	q := `SELECT at, up FROM hc_flips WHERE bucket = ? AND at >= ? ORDER BY at DESC`
	args := []any{bucket, ts(from)}
	if from.IsZero() {
		args[1] = ""
	}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HCFlip
	for rows.Next() {
		var f HCFlip
		var at string
		if err := rows.Scan(&at, &f.Up); err != nil {
			return nil, err
		}
		f.At = parseTS(at)
		out = append(out, f)
	}
	return out, rows.Err()
}

// HCDay : un jour (de Paris) où l'état d'un poste a été relevé.
type HCDay struct {
	Day       string // AAAA-MM-JJ
	Success   bool   // au moins un succès observé ce jour-là
	EndStatus string // dernier état relevé ce jour-là
	ReadAt    time.Time
}

// NoteHCDay note un relevé du jour day : success ne fait qu'ajouter (un succès
// observé reste) ; status, s'il n'est pas vide, devient l'état de fin de jour.
func (s *Store) NoteHCDay(ctx context.Context, bucket, day string, success bool, status string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO hc_days (bucket, day, success, end_status, read_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(bucket, day) DO UPDATE SET success = MAX(success, excluded.success),
		end_status = CASE WHEN excluded.end_status = '' THEN end_status ELSE excluded.end_status END,
		read_at = excluded.read_at`, bucket, day, success, status, ts(s.now()))
	return err
}

// HCDays renvoie les jours relevés d'un poste, de from à to inclus (AAAA-MM-JJ).
func (s *Store) HCDays(ctx context.Context, bucket, from, to string) ([]HCDay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT day, success, end_status, read_at FROM hc_days
		WHERE bucket = ? AND day >= ? AND day <= ? ORDER BY day`, bucket, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HCDay
	for rows.Next() {
		var d HCDay
		var at string
		if err := rows.Scan(&d.Day, &d.Success, &d.EndStatus, &at); err != nil {
			return nil, err
		}
		d.ReadAt = parseTS(at)
		out = append(out, d)
	}
	return out, rows.Err()
}

// HCSuccessDays compte les jours avec au moins un succès observé, de from à to inclus
// (AAAA-MM-JJ, jours de Paris), et les jours relevés : ce que lit le rapport mensuel
// (EVO-13, lot 2). Un jour non relevé (console fermée) n'est compté ni en succès ni en
// échec.
func (s *Store) HCSuccessDays(ctx context.Context, bucket, from, to string) (success, read int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(success), 0), COUNT(*) FROM hc_days
		WHERE bucket = ? AND day >= ? AND day <= ?`, bucket, from, to).Scan(&success, &read)
	return success, read, err
}
