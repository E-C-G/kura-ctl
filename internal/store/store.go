// Package store est la base locale de la console : un fichier SQLite dans le dossier
// de données de l'utilisateur. Clients, buckets importés, réglages relevés, usage
// quotidien, journal d'audit (ajout seul). Aucun secret n'y est écrit.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

// Store est la base ouverte.
type Store struct {
	db  *sql.DB
	who string // compte du système, pour l'audit
	now func() time.Time
}

// Open ouvre (ou crée) la base et applique les migrations.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("chemin de base invalide (« ? ») : %s", path)
	}
	// Les PRAGMA passent par le DSN : ils valent pour toute connexion, y compris
	// celles que database/sql rouvre. Une seule connexion : un seul utilisateur.
	db, err := sql.Open(driverName, dsn(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var fk int
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		db.Close()
		return nil, fmt.Errorf("ouverture de la base : clés étrangères inactives (%v)", err)
	}
	s := &Store{db: db, now: time.Now, who: "inconnu"}
	if u, err := user.Current(); err == nil {
		s.who = u.Username
	}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migration de la base : %w", err)
	}
	return s, nil
}

// SetClock remplace l'horloge des dates enregistrées (tests).
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// Close ferme la base.
func (s *Store) Close() error { return s.db.Close() }

var migrations = []string{
	// 1 : schéma initial (lot 1 : observer).
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);
	CREATE TABLE clients (
		code       TEXT PRIMARY KEY,
		name       TEXT NOT NULL,
		created_at TEXT NOT NULL
	);
	CREATE TABLE buckets (
		name            TEXT PRIMARY KEY,
		region          TEXT NOT NULL,
		client_code     TEXT NOT NULL REFERENCES clients(code),
		poste           TEXT NOT NULL DEFAULT '',
		imported_at     TEXT NOT NULL,
		audited_at      TEXT,
		settings_json   TEXT,
		deviations_json TEXT,
		audit_error     TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE usage_daily (
		bucket          TEXT NOT NULL REFERENCES buckets(name) ON DELETE CASCADE,
		day             TEXT NOT NULL,
		active_bytes    INTEGER NOT NULL,
		padded_bytes    INTEGER NOT NULL,
		metadata_bytes  INTEGER NOT NULL DEFAULT 0,
		deleted_bytes   INTEGER NOT NULL,
		objects         INTEGER NOT NULL,
		deleted_objects INTEGER NOT NULL,
		upload_bytes    INTEGER NOT NULL DEFAULT 0,
		download_bytes  INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (bucket, day)
	);
	CREATE TABLE audit (
		id     INTEGER PRIMARY KEY AUTOINCREMENT,
		at     TEXT NOT NULL,
		who    TEXT NOT NULL,
		action TEXT NOT NULL,
		target TEXT NOT NULL,
		result TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT ''
	);
	CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit
		BEGIN SELECT RAISE(ABORT, 'journal d''audit en ajout seul'); END;
	CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit
		BEGIN SELECT RAISE(ABORT, 'journal d''audit en ajout seul'); END;`,
	// 2 : résultat de la dernière collecte de l'usage, affiché sur la page du bucket.
	`ALTER TABLE buckets ADD COLUMN collected_at TEXT;
	ALTER TABLE buckets ADD COLUMN collect_error TEXT NOT NULL DEFAULT '';`,
	// 3 : clés d'accès des postes créées par la console (métadonnées seulement :
	// le secret ne quitte la console que dans le paquet .kura).
	`CREATE TABLE access_keys (
		id              TEXT PRIMARY KEY,
		user_name       TEXT NOT NULL,
		bucket          TEXT NOT NULL REFERENCES buckets(name),
		credential_name TEXT NOT NULL,
		status          TEXT NOT NULL,
		created_at      TEXT NOT NULL,
		downloaded_at   TEXT,
		installed_at    TEXT,
		deactivated_at  TEXT,
		deleted_at      TEXT
	);
	CREATE INDEX access_keys_bucket ON access_keys(bucket);`,
	// 4 : configuration du poste préparée dans la console (lot 3). Aucun secret : ils n'y
	// figurent que par référence credential:<nom>.
	`CREATE TABLE poste_configs (
		bucket     TEXT PRIMARY KEY REFERENCES buckets(name),
		yaml       TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);`,
	// 5 : système du poste (kit d'installation et règles de sa configuration).
	`ALTER TABLE buckets ADD COLUMN platform TEXT NOT NULL DEFAULT 'windows';`,
	// 6 : configuration connue sur le poste (importée du poste, ou installée par un paquet
	// d'installation complète) : empreinte aux fins de ligne près (poste.TextSHA256) et
	// date. Vide : inconnue.
	`ALTER TABLE poste_configs ADD COLUMN poste_sha TEXT NOT NULL DEFAULT '';
	ALTER TABLE poste_configs ADD COLUMN poste_at TEXT NOT NULL DEFAULT '';`,
	// 7 : bucket retiré du suivi après sa suppression chez Wasabi. La ligne reste, avec
	// son usage, ses clés et sa configuration : historique et facturation.
	`ALTER TABLE buckets ADD COLUMN removed_at TEXT;`,
	// 8 : champs complémentaires du poste pour la fiche de restauration (EVO-07) :
	// contact chez le client, détenteur des clés privées et où il les garde, remarques.
	// Texte libre, sans secret (vérifié avant l'enregistrement).
	`CREATE TABLE poste_notes (
		bucket         TEXT PRIMARY KEY REFERENCES buckets(name),
		contact_name   TEXT NOT NULL DEFAULT '',
		contact_phone  TEXT NOT NULL DEFAULT '',
		key_holders    TEXT NOT NULL DEFAULT '',
		key_locations  TEXT NOT NULL DEFAULT '',
		restore_notes  TEXT NOT NULL DEFAULT '',
		updated_at     TEXT NOT NULL
	);`,
	// 9 : dernière fiche de restauration ou consigne remise par poste (EVO-07, lot 2) :
	// empreinte de ce qu'elle décrivait, pour signaler celle à réimprimer quand la
	// configuration, les réglages, les clés ou les destinataires changent.
	`CREATE TABLE fiche_issued (
		bucket       TEXT NOT NULL REFERENCES buckets(name),
		kind         TEXT NOT NULL,
		fingerprint  TEXT NOT NULL,
		lang         TEXT NOT NULL,
		how          TEXT NOT NULL,
		at           TEXT NOT NULL,
		PRIMARY KEY (bucket, kind)
	);`,
	// 10 : rapport mensuel par client (EVO-13, lot 1) : prix de vente du client (euros
	// HT, NULL : non réglé), rapports produits (le PDF n'est pas gardé, seulement son
	// empreinte), dernière utilisation connue des clés des postes (relevée chez Wasabi
	// par la page du bucket et la confirmation d'installation).
	`ALTER TABLE clients ADD COLUMN sale_price_per_poste REAL;
	ALTER TABLE clients ADD COLUMN sale_price_per_tb REAL;
	ALTER TABLE clients ADD COLUMN sale_minimum REAL;
	CREATE TABLE report_issued (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		client_code TEXT NOT NULL REFERENCES clients(code),
		month       TEXT NOT NULL,
		variant     TEXT NOT NULL,
		lang        TEXT NOT NULL,
		version     INTEGER NOT NULL,
		sha256      TEXT NOT NULL,
		how         TEXT NOT NULL,
		who         TEXT NOT NULL,
		at          TEXT NOT NULL
	);
	CREATE INDEX report_issued_client ON report_issued(client_code, month);
	ALTER TABLE access_keys ADD COLUMN last_used_at TEXT;
	ALTER TABLE access_keys ADD COLUMN last_used_read_at TEXT;`,
	// 11 : état des postes lu chez healthchecks (EVO-05, lot 1). hc_links : check lié à
	// chaque poste, par son unique_key (clé en lecture seule : ni UUID ni URL de ping) ;
	// unique_key NULL : poste délié à la main, pas de lien automatique. hc_state :
	// dernier état relevé de ce check (status « missing » : check introuvable).
	`CREATE TABLE hc_links (
		bucket      TEXT PRIMARY KEY REFERENCES buckets(name),
		unique_key  TEXT UNIQUE,
		how         TEXT NOT NULL,
		linked_at   TEXT NOT NULL
	);
	CREATE TABLE hc_state (
		bucket      TEXT PRIMARY KEY REFERENCES buckets(name),
		unique_key  TEXT NOT NULL,
		name        TEXT NOT NULL DEFAULT '',
		slug        TEXT NOT NULL DEFAULT '',
		status      TEXT NOT NULL,
		started     INTEGER NOT NULL DEFAULT 0,
		last_ping   TEXT,
		next_ping   TEXT,
		timeout     INTEGER NOT NULL DEFAULT 0,
		schedule    TEXT NOT NULL DEFAULT '',
		tz          TEXT NOT NULL DEFAULT '',
		grace       INTEGER NOT NULL DEFAULT 0,
		read_at     TEXT NOT NULL
	);`,
	// 12 : historique de l'état des postes (EVO-05, lot 2). hc_flips : changements
	// d'état relevés chez healthchecks, gardés sans limite (l'API n'en garde que trois
	// mois) ; up = 1 : passage à up, 0 : à down. hc_days : jours où la console a relevé
	// l'état (jour de Paris), avec au moins un succès observé ou non, et l'état en fin
	// de jour ; un jour absent n'a pas été relevé (console fermée).
	`CREATE TABLE hc_flips (
		bucket  TEXT NOT NULL REFERENCES buckets(name),
		at      TEXT NOT NULL,
		up      INTEGER NOT NULL,
		PRIMARY KEY (bucket, at)
	);
	CREATE TABLE hc_days (
		bucket      TEXT NOT NULL REFERENCES buckets(name),
		day         TEXT NOT NULL,
		success     INTEGER NOT NULL DEFAULT 0,
		end_status  TEXT NOT NULL DEFAULT '',
		read_at     TEXT NOT NULL,
		PRIMARY KEY (bucket, day)
	);`,
	// 13 : clés de signature des certificats de PRA (EVO-22, lot 2). Clés publiques
	// seulement : la clé privée ne vit que dans le paquet .kura et dans le coffre du
	// poste. status : en_attente (paquet pas encore téléchargé), active, remplacee
	// (gardée pour vérifier les certificats signés avant replaced_at), revoquee.
	`CREATE TABLE poste_signing_keys (
		fingerprint   TEXT PRIMARY KEY,
		bucket        TEXT NOT NULL REFERENCES buckets(name),
		public_key    TEXT NOT NULL,
		origin        TEXT NOT NULL,
		access_key_id TEXT NOT NULL DEFAULT '',
		status        TEXT NOT NULL,
		created_at    TEXT NOT NULL,
		activated_at  TEXT,
		replaced_at   TEXT,
		revoked_at    TEXT
	);
	CREATE INDEX poste_signing_keys_bucket ON poste_signing_keys(bucket);`,
	// 14 : certificats de PRA importés (EVO-22, lot 3), vérifiés avant d'être gardés.
	// signed : le fichier tel qu'importé (aucun secret), pour le PDF et sa pièce jointe.
	`CREATE TABLE pra_certificates (
		digest        TEXT PRIMARY KEY,
		bucket        TEXT NOT NULL REFERENCES buckets(name),
		run_id        TEXT NOT NULL,
		number        TEXT NOT NULL,
		fingerprint   TEXT NOT NULL,
		result        TEXT NOT NULL,
		tested_at     TEXT NOT NULL,
		issued_at     TEXT NOT NULL,
		imported_at   TEXT NOT NULL,
		signed        BLOB NOT NULL,
		UNIQUE (bucket, run_id)
	);
	CREATE INDEX pra_certificates_bucket ON pra_certificates(bucket, tested_at);`,
}

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := s.db.QueryRow(`SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.db.Exec(`INSERT INTO schema_version VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("base en version %d, plus récente que cette console (%d) : mettre à jour kura-ctl", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d : %w", i+1, err)
		}
		if _, err := tx.Exec(`UPDATE schema_version SET version = ?`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// --- audit --------------------------------------------------------------------

// Résultats d'une action auditée.
const (
	ResultOK    = "ok"
	ResultError = "erreur"
)

// AuditEntry est une ligne du journal d'audit.
type AuditEntry struct {
	ID     int64
	At     time.Time
	Who    string
	Action string
	Target string
	Result string
	Detail string
}

// Audit ajoute une ligne au journal. Ne jamais y mettre de secret.
func (s *Store) Audit(ctx context.Context, action, target, result, detail string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit (at, who, action, target, result, detail) VALUES (?, ?, ?, ?, ?, ?)`,
		ts(s.now()), s.who, action, target, result, detail)
	return err
}

// AuditLog renvoie les dernières lignes du journal, la plus récente d'abord.
func (s *Store) AuditLog(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, who, action, target, result, detail FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var at string
		if err := rows.Scan(&e.ID, &at, &e.Who, &e.Action, &e.Target, &e.Result, &e.Detail); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// --- réglages ----------------------------------------------------------------

// Setting lit un réglage ; def s'il est absent.
func (s *Store) Setting(ctx context.Context, key, def string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	return v, err
}

// SetSetting enregistre un réglage.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// --- clients et buckets --------------------------------------------------------

// Client regroupe des postes.
type Client struct {
	Code string
	Name string
}

// EnsureClient crée le client s'il n'existe pas.
func (s *Store) EnsureClient(ctx context.Context, c Client) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO clients (code, name, created_at) VALUES (?, ?, ?)
		ON CONFLICT(code) DO NOTHING`, c.Code, c.Name, ts(s.now()))
	return err
}

// Clients renvoie les clients, par code.
func (s *Store) Clients(ctx context.Context) ([]Client, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT code, name FROM clients ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Client
	for rows.Next() {
		var c Client
		if err := rows.Scan(&c.Code, &c.Name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Bucket est un bucket importé dans la console.
type Bucket struct {
	Name           string
	Region         string
	ClientCode     string
	Poste          string
	ImportedAt     time.Time
	AuditedAt      time.Time // zéro : jamais audité
	SettingsJSON   string    // réglages relevés (wasabi.Settings)
	DeviationsJSON string    // écarts au modèle ([]wasabi.Deviation)
	AuditError     string
	CollectedAt    time.Time // zéro : jamais collecté
	CollectError   string    // erreur de la dernière collecte ("" : réussie)
	Platform       Platform  // système du poste
	RemovedAt      time.Time // zéro : suivi ; sinon retiré du suivi (supprimé chez Wasabi)
}

// Platform : système et architecture du poste d'un bucket.
type Platform string

const (
	PlatformWindows    Platform = "windows"
	PlatformLinuxAMD64 Platform = "linux-amd64"
	PlatformLinuxARM64 Platform = "linux-arm64"
)

// Platforms : systèmes pris en charge, dans l'ordre d'affichage.
var Platforms = []Platform{PlatformWindows, PlatformLinuxAMD64, PlatformLinuxARM64}

// Valid : système pris en charge par la console.
func (p Platform) Valid() bool {
	for _, q := range Platforms {
		if p == q {
			return true
		}
	}
	return false
}

// OS : windows ou linux (GOOS de kura-agent).
func (p Platform) OS() string {
	goos, _, _ := strings.Cut(string(p), "-")
	return goos
}

// Arch : amd64 ou arm64 (GOARCH de kura-agent).
func (p Platform) Arch() string {
	if _, arch, ok := strings.Cut(string(p), "-"); ok {
		return arch
	}
	return "amd64"
}

// Linux : poste sous Linux (Ubuntu 24.04 ou Debian 12).
func (p Platform) Linux() bool { return p.OS() == "linux" }

// Label : nom affiché.
func (p Platform) Label() string {
	switch p {
	case PlatformWindows:
		return "Windows (64 bits)"
	case PlatformLinuxAMD64:
		return "Ubuntu 24.04 / Debian 12 (amd64)"
	case PlatformLinuxARM64:
		return "Ubuntu 24.04 / Debian 12 (arm64)"
	}
	return string(p)
}

// ErrNotFound : bucket inconnu de la console.
var ErrNotFound = errors.New("bucket inconnu de la console")

// ImportBucket déclare un bucket existant (aucune écriture chez Wasabi).
func (s *Store) ImportBucket(ctx context.Context, b Bucket) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO buckets (name, region, client_code, poste, imported_at) VALUES (?, ?, ?, ?, ?)`,
		b.Name, b.Region, b.ClientCode, b.Poste, ts(s.now()))
	return err
}

const bucketCols = `name, region, client_code, poste, imported_at, COALESCE(audited_at, ''),
	COALESCE(settings_json, ''), COALESCE(deviations_json, ''), audit_error,
	COALESCE(collected_at, ''), collect_error, platform, COALESCE(removed_at, '')`

func scanBucket(sc interface{ Scan(...any) error }) (Bucket, error) {
	var b Bucket
	var imported, audited, collected, removed string
	err := sc.Scan(&b.Name, &b.Region, &b.ClientCode, &b.Poste, &imported, &audited, &b.SettingsJSON, &b.DeviationsJSON, &b.AuditError,
		&collected, &b.CollectError, &b.Platform, &removed)
	b.ImportedAt, b.AuditedAt, b.CollectedAt, b.RemovedAt = parseTS(imported), parseTS(audited), parseTS(collected), parseTS(removed)
	return b, err
}

// Buckets renvoie les buckets suivis (importés et pas retirés), par client puis nom.
func (s *Store) Buckets(ctx context.Context) ([]Bucket, error) {
	return s.bucketList(ctx, `WHERE removed_at IS NULL ORDER BY client_code, name`)
}

// RemovedBuckets renvoie les buckets retirés du suivi, les plus récents d'abord.
func (s *Store) RemovedBuckets(ctx context.Context) ([]Bucket, error) {
	return s.bucketList(ctx, `WHERE removed_at IS NOT NULL ORDER BY removed_at DESC, name`)
}

func (s *Store) bucketList(ctx context.Context, where string) ([]Bucket, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+bucketCols+` FROM buckets `+where)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		b, err := scanBucket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Bucket renvoie un bucket suivi ; un bucket retiré du suivi est ErrNotFound
// (RemovedBucket le donne).
func (s *Store) Bucket(ctx context.Context, name string) (Bucket, error) {
	return s.oneBucket(ctx, name, `removed_at IS NULL`)
}

// RemovedBucket renvoie un bucket retiré du suivi.
func (s *Store) RemovedBucket(ctx context.Context, name string) (Bucket, error) {
	return s.oneBucket(ctx, name, `removed_at IS NOT NULL`)
}

func (s *Store) oneBucket(ctx context.Context, name, cond string) (Bucket, error) {
	b, err := scanBucket(s.db.QueryRowContext(ctx, `SELECT `+bucketCols+` FROM buckets WHERE name = ? AND `+cond, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Bucket{}, ErrNotFound
	}
	return b, err
}

// RemoveBucket retire un bucket du suivi : il sort des listes, des actualisations et
// de la vue d'ensemble ; son usage, ses clés et sa configuration restent en base.
// ErrNotFound s'il n'est pas suivi (inconnu, ou déjà retiré).
func (s *Store) RemoveBucket(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE buckets SET removed_at = ? WHERE name = ? AND removed_at IS NULL`, ts(s.now()), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveCollect enregistre le résultat de la dernière collecte de l'usage.
func (s *Store) SaveCollect(ctx context.Context, name, collectErr string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE buckets SET collected_at = ?, collect_error = ? WHERE name = ?`,
		ts(s.now()), collectErr, name)
	return err
}

// SaveBucketAudit enregistre le résultat d'un audit des réglages.
func (s *Store) SaveBucketAudit(ctx context.Context, name, settingsJSON, deviationsJSON, auditErr string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE buckets SET audited_at = ?, settings_json = ?, deviations_json = ?, audit_error = ? WHERE name = ?`,
		ts(s.now()), settingsJSON, deviationsJSON, auditErr, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- usage --------------------------------------------------------------------

// Usage est l'utilisation d'un bucket un jour donné (API Stats de Wasabi).
type Usage struct {
	Bucket         string
	Day            string // YYYY-MM-DD (UTC)
	ActiveBytes    int64  // RawStorageSizeBytes : données courantes et versions
	PaddedBytes    int64  // PaddedStorageSizeBytes : stockage facturé (objets arrondis à 4 Ko)
	MetadataBytes  int64  // MetadataStorageSizeBytes : facturé avec le stockage actif
	DeletedBytes   int64  // DeletedStorageSizeBytes : supprimé avant 90 jours, encore facturé
	Objects        int64
	DeletedObjects int64
	UploadBytes    int64
	DownloadBytes  int64
}

// UpsertUsage enregistre (ou remplace) des journées d'usage, en une transaction.
func (s *Store) UpsertUsage(ctx context.Context, rows []Usage) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `INSERT INTO usage_daily
		(bucket, day, active_bytes, padded_bytes, metadata_bytes, deleted_bytes, objects, deleted_objects, upload_bytes, download_bytes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bucket, day) DO UPDATE SET
			active_bytes = excluded.active_bytes, padded_bytes = excluded.padded_bytes, metadata_bytes = excluded.metadata_bytes,
			deleted_bytes = excluded.deleted_bytes, objects = excluded.objects,
			deleted_objects = excluded.deleted_objects, upload_bytes = excluded.upload_bytes,
			download_bytes = excluded.download_bytes`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, u := range rows {
		if _, err := st.ExecContext(ctx, u.Bucket, u.Day, u.ActiveBytes, u.PaddedBytes, u.MetadataBytes, u.DeletedBytes,
			u.Objects, u.DeletedObjects, u.UploadBytes, u.DownloadBytes); err != nil {
			return fmt.Errorf("usage %s %s : %w", u.Bucket, u.Day, err)
		}
	}
	return tx.Commit()
}

// FirstUsageDay renvoie le premier jour où le bucket contenait des données ("" si aucun).
func (s *Store) FirstUsageDay(ctx context.Context, bucket string) (string, error) {
	var d sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT MIN(day) FROM usage_daily WHERE bucket = ? AND padded_bytes > 0`, bucket).Scan(&d)
	return d.String, err
}

// LastUsageDay renvoie le dernier jour enregistré pour un bucket ("" si aucun).
func (s *Store) LastUsageDay(ctx context.Context, bucket string) (string, error) {
	var d sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT MAX(day) FROM usage_daily WHERE bucket = ?`, bucket).Scan(&d)
	return d.String, err
}

// UsageRange renvoie l'usage d'un bucket entre deux jours inclus, par jour croissant.
// bucket vide : tous les buckets.
func (s *Store) UsageRange(ctx context.Context, bucket, from, to string) ([]Usage, error) {
	q := `SELECT bucket, day, active_bytes, padded_bytes, metadata_bytes, deleted_bytes, objects, deleted_objects, upload_bytes, download_bytes
		FROM usage_daily WHERE day >= ? AND day <= ?`
	args := []any{from, to}
	if bucket != "" {
		q += ` AND bucket = ?`
		args = append(args, bucket)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY day, bucket`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usage
	for rows.Next() {
		var u Usage
		if err := rows.Scan(&u.Bucket, &u.Day, &u.ActiveBytes, &u.PaddedBytes, &u.MetadataBytes, &u.DeletedBytes,
			&u.Objects, &u.DeletedObjects, &u.UploadBytes, &u.DownloadBytes); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- clés d'accès des postes -------------------------------------------------------

// États d'une clé de poste.
const (
	KeyIssued      = "remise"     // créée, paquet généré, installation non confirmée
	KeyInstalled   = "installee"  // installation confirmée par l'éditeur
	KeyDeactivated = "desactivee" // désactivée (rotation ou révocation)
	KeyDeleted     = "supprimee"
)

// AccessKey est une clé de poste créée par la console.
type AccessKey struct {
	ID             string
	UserName       string
	Bucket         string
	CredentialName string
	Status         string
	CreatedAt      time.Time
	DownloadedAt   time.Time
	InstalledAt    time.Time
	DeactivatedAt  time.Time
	DeletedAt      time.Time
	// LastUsedAt : dernière utilisation lue chez Wasabi (zéro : inconnue, ou jamais
	// relevée) ; LastUsedReadAt : date de ce relevé (zéro : jamais relevée).
	LastUsedAt     time.Time
	LastUsedReadAt time.Time
}

// AddKey enregistre une clé créée.
func (s *Store) AddKey(ctx context.Context, k AccessKey) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO access_keys (id, user_name, bucket, credential_name, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		k.ID, k.UserName, k.Bucket, k.CredentialName, KeyIssued, ts(s.now()))
	return err
}

// Keys renvoie les clés d'un bucket ("" : toutes), les plus récentes d'abord.
func (s *Store) Keys(ctx context.Context, bucket string) ([]AccessKey, error) {
	q := `SELECT id, user_name, bucket, credential_name, status, created_at, COALESCE(downloaded_at, ''),
		COALESCE(installed_at, ''), COALESCE(deactivated_at, ''), COALESCE(deleted_at, ''),
		COALESCE(last_used_at, ''), COALESCE(last_used_read_at, '') FROM access_keys`
	var args []any
	if bucket != "" {
		q += ` WHERE bucket = ?`
		args = append(args, bucket)
	}
	// rowid : ordre de création exact, même pour deux clés créées dans la même seconde.
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at DESC, rowid DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessKey
	for rows.Next() {
		var k AccessKey
		var c, dl, in, de, del, lu, lr string
		if err := rows.Scan(&k.ID, &k.UserName, &k.Bucket, &k.CredentialName, &k.Status, &c, &dl, &in, &de, &del, &lu, &lr); err != nil {
			return nil, err
		}
		k.CreatedAt, k.DownloadedAt, k.InstalledAt, k.DeactivatedAt, k.DeletedAt = parseTS(c), parseTS(dl), parseTS(in), parseTS(de), parseTS(del)
		k.LastUsedAt, k.LastUsedReadAt = parseTS(lu), parseTS(lr)
		out = append(out, k)
	}
	return out, rows.Err()
}

// Key renvoie une clé.
func (s *Store) Key(ctx context.Context, id string) (AccessKey, error) {
	all, err := s.Keys(ctx, "")
	if err != nil {
		return AccessKey{}, err
	}
	for _, k := range all {
		if k.ID == id {
			return k, nil
		}
	}
	return AccessKey{}, ErrNotFound
}

// NoteKeyLastUsed garde la dernière utilisation d'une clé lue chez Wasabi (zéro :
// Wasabi n'en indique pas), avec la date du relevé, pour le rapport mensuel.
func (s *Store) NoteKeyLastUsed(ctx context.Context, id string, used time.Time) error {
	var v any
	if !used.IsZero() {
		v = ts(used)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE access_keys SET last_used_at = ?, last_used_read_at = ? WHERE id = ?`, v, ts(s.now()), id)
	return err
}

// MarkKeyDownloaded note le téléchargement du paquet.
func (s *Store) MarkKeyDownloaded(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE access_keys SET downloaded_at = ? WHERE id = ?`, ts(s.now()), id)
	return err
}

// SetKeyStatus change l'état d'une clé et date le changement.
func (s *Store) SetKeyStatus(ctx context.Context, id, status string) error {
	col := map[string]string{KeyInstalled: "installed_at", KeyDeactivated: "deactivated_at", KeyDeleted: "deleted_at"}[status]
	q := `UPDATE access_keys SET status = ?`
	if col != "" {
		q += `, ` + col + ` = ?`
	}
	args := []any{status}
	if col != "" {
		args = append(args, ts(s.now()))
	}
	if status == KeyInstalled || status == KeyIssued { // réactivation : plus désactivée
		q += `, deactivated_at = NULL`
	}
	res, err := s.db.ExecContext(ctx, q+` WHERE id = ?`, append(args, id)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PosteConfig est la configuration du poste d'un bucket, préparée dans la console.
type PosteConfig struct {
	Bucket    string
	YAML      string
	UpdatedAt time.Time
	// PosteSHA : empreinte (poste.TextSHA256) de la configuration connue sur le poste,
	// importée du poste ou installée par un paquet ; vide : inconnue. PosteAt : sa date.
	PosteSHA string
	PosteAt  time.Time
}

// PosteConfig renvoie la configuration enregistrée (ErrNotFound : aucune).
func (s *Store) PosteConfig(ctx context.Context, bucket string) (PosteConfig, error) {
	var c PosteConfig
	var at, posteAt string
	err := s.db.QueryRowContext(ctx, `SELECT bucket, yaml, updated_at, poste_sha, poste_at FROM poste_configs WHERE bucket = ?`, bucket).
		Scan(&c.Bucket, &c.YAML, &at, &c.PosteSHA, &posteAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.UpdatedAt = parseTS(at)
	if posteAt != "" {
		c.PosteAt = parseTS(posteAt)
	}
	return c, err
}

// ImportPosteConfig remplace la configuration de la console par celle relevée sur le poste,
// d'empreinte posteSHA : la console et le poste sont alors d'accord.
func (s *Store) ImportPosteConfig(ctx context.Context, bucket string, platform Platform, yaml, posteSHA string) error {
	if err := s.SavePosteConfig(ctx, bucket, platform, yaml); err != nil {
		return err
	}
	return s.SetPosteSHA(ctx, bucket, posteSHA)
}

// SetBucketPoste change le nom du poste d'un bucket suivi (celui que portent ses
// certificats de PRA et ses documents).
func (s *Store) SetBucketPoste(ctx context.Context, bucket, poste string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE buckets SET poste = ? WHERE name = ? AND removed_at IS NULL`, poste, bucket)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPosteSHA note l'empreinte de la configuration désormais connue sur le poste
// (importée, installée par un paquet, ou appliquée par config apply).
func (s *Store) SetPosteSHA(ctx context.Context, bucket, posteSHA string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE poste_configs SET poste_sha = ?, poste_at = ? WHERE bucket = ?`, posteSHA, ts(s.now()), bucket)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// SavePosteConfig enregistre (ou remplace) la configuration du poste d'un bucket, et
// le système du poste pour lequel elle a été vérifiée.
func (s *Store) SavePosteConfig(ctx context.Context, bucket string, platform Platform, yaml string) error {
	if !platform.Valid() {
		return fmt.Errorf("système du poste inconnu : %q", platform)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE buckets SET platform = ? WHERE name = ?`, string(platform), bucket)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO poste_configs (bucket, yaml, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(bucket) DO UPDATE SET yaml = excluded.yaml, updated_at = excluded.updated_at`, bucket, yaml, ts(s.now())); err != nil {
		return err
	}
	return tx.Commit()
}

// PosteNotes : champs complémentaires du poste, saisis sur sa page pour la fiche de
// restauration. Aucun secret (vérifié par la console avant l'enregistrement).
type PosteNotes struct {
	ContactName  string // contact chez le client
	ContactPhone string
	KeyHolders   string // détenteurs des clés privées age ou gpg
	KeyLocations string // où ils disent les garder
	RestoreNotes string // ordre de reprise, logiciel à réinstaller…
	UpdatedAt    time.Time
}

// Empty : aucun champ renseigné.
func (n PosteNotes) Empty() bool {
	return n.ContactName == "" && n.ContactPhone == "" && n.KeyHolders == "" && n.KeyLocations == "" && n.RestoreNotes == ""
}

// PosteNotes renvoie les champs complémentaires du poste (vides s'il n'y en a pas).
func (s *Store) PosteNotes(ctx context.Context, bucket string) (PosteNotes, error) {
	var n PosteNotes
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT contact_name, contact_phone, key_holders, key_locations, restore_notes, updated_at
		FROM poste_notes WHERE bucket = ?`, bucket).Scan(&n.ContactName, &n.ContactPhone, &n.KeyHolders, &n.KeyLocations, &n.RestoreNotes, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return PosteNotes{}, nil
	}
	n.UpdatedAt = parseTS(at)
	return n, err
}

// SavePosteNotes enregistre (ou remplace) les champs complémentaires du poste.
func (s *Store) SavePosteNotes(ctx context.Context, bucket string, n PosteNotes) error {
	if _, err := s.Bucket(ctx, bucket); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO poste_notes (bucket, contact_name, contact_phone, key_holders, key_locations, restore_notes, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bucket) DO UPDATE SET contact_name = excluded.contact_name, contact_phone = excluded.contact_phone,
			key_holders = excluded.key_holders, key_locations = excluded.key_locations, restore_notes = excluded.restore_notes,
			updated_at = excluded.updated_at`,
		bucket, n.ContactName, n.ContactPhone, n.KeyHolders, n.KeyLocations, n.RestoreNotes, ts(s.now()))
	return err
}

// FicheIssued : dernière fiche (ou consigne) remise pour un poste : imprimée depuis la
// page, ou téléchargée en PDF ou en Markdown.
type FicheIssued struct {
	Kind        string // fiche ou consigne
	Fingerprint string // empreinte de ce qu'elle décrivait
	Lang        string
	How         string // impression, PDF, Markdown, recueil du client
	At          time.Time
}

// MarkFicheIssued note la remise d'une fiche ou d'une consigne (remplace la précédente).
func (s *Store) MarkFicheIssued(ctx context.Context, bucket string, f FicheIssued) error {
	if _, err := s.Bucket(ctx, bucket); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO fiche_issued (bucket, kind, fingerprint, lang, how, at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bucket, kind) DO UPDATE SET fingerprint = excluded.fingerprint, lang = excluded.lang,
			how = excluded.how, at = excluded.at`,
		bucket, f.Kind, f.Fingerprint, f.Lang, f.How, ts(s.now()))
	return err
}

// FichesIssued : dernières remises du poste, par nature (fiche, consigne).
func (s *Store) FichesIssued(ctx context.Context, bucket string) (map[string]FicheIssued, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, fingerprint, lang, how, at FROM fiche_issued WHERE bucket = ?`, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]FicheIssued{}
	for rows.Next() {
		var f FicheIssued
		var at string
		if err := rows.Scan(&f.Kind, &f.Fingerprint, &f.Lang, &f.How, &at); err != nil {
			return nil, err
		}
		f.At = parseTS(at)
		out[f.Kind] = f
	}
	return out, rows.Err()
}

// --- rapport mensuel (EVO-13) ---------------------------------------------------

// SalePrice : prix de vente d'un client, en euros HT. nil : non réglé.
type SalePrice struct {
	PerPoste *float64 // forfait par poste et par mois
	PerTB    *float64 // stockage, par To et par mois (volume moyen du mois)
	Minimum  *float64 // montant minimum par mois (facultatif)
}

// Set : au moins un des deux prix est réglé (le minimum seul ne fait pas un prix).
func (p SalePrice) Set() bool { return p.PerPoste != nil || p.PerTB != nil }

// Equal : mêmes valeurs.
func (p SalePrice) Equal(q SalePrice) bool {
	eq := func(a, b *float64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return eq(p.PerPoste, q.PerPoste) && eq(p.PerTB, q.PerTB) && eq(p.Minimum, q.Minimum)
}

// ErrNoClient : client inconnu de la console.
var ErrNoClient = errors.New("client inconnu de la console")

// Client renvoie un client.
func (s *Store) Client(ctx context.Context, code string) (Client, error) {
	var c Client
	err := s.db.QueryRowContext(ctx, `SELECT code, name FROM clients WHERE code = ?`, code).Scan(&c.Code, &c.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNoClient
	}
	return c, err
}

// SalePrice renvoie le prix de vente d'un client.
func (s *Store) SalePrice(ctx context.Context, code string) (SalePrice, error) {
	var a, b, c sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT sale_price_per_poste, sale_price_per_tb, sale_minimum FROM clients WHERE code = ?`, code).Scan(&a, &b, &c)
	if errors.Is(err, sql.ErrNoRows) {
		return SalePrice{}, ErrNoClient
	}
	ptr := func(n sql.NullFloat64) *float64 {
		if !n.Valid {
			return nil
		}
		v := n.Float64
		return &v
	}
	return SalePrice{PerPoste: ptr(a), PerTB: ptr(b), Minimum: ptr(c)}, err
}

// SetSalePrice remplace le prix de vente d'un client.
func (s *Store) SetSalePrice(ctx context.Context, code string, p SalePrice) error {
	val := func(f *float64) any {
		if f == nil {
			return nil
		}
		return *f
	}
	res, err := s.db.ExecContext(ctx, `UPDATE clients SET sale_price_per_poste = ?, sale_price_per_tb = ?, sale_minimum = ? WHERE code = ?`,
		val(p.PerPoste), val(p.PerTB), val(p.Minimum), code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoClient
	}
	return nil
}

// ClientBuckets renvoie tous les buckets d'un client, suivis ou retirés du suivi, par
// nom : le rapport d'un mois passé compte aussi un bucket retiré depuis.
func (s *Store) ClientBuckets(ctx context.Context, code string) ([]Bucket, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+bucketCols+` FROM buckets WHERE client_code = ? ORDER BY name`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		b, err := scanBucket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ReportIssued : un rapport mensuel produit en PDF. Le PDF n'est pas gardé.
type ReportIssued struct {
	ID      int64
	Client  string
	Month   string // AAAA-MM
	Variant string // client ou interne
	Lang    string
	Version int    // 1 pour le premier PDF de ce client, ce mois et cette version
	SHA256  string // empreinte du fichier PDF
	How     string // console, zip du mois, commande
	Who     string
	At      time.Time
}

// NextReportVersion : numéro du prochain rapport de ce client, ce mois et cette version
// (client ou interne), toutes langues confondues.
func (s *Store) NextReportVersion(ctx context.Context, client, month, variant string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM report_issued WHERE client_code = ? AND month = ? AND variant = ?`,
		client, month, variant).Scan(&n)
	return n + 1, err
}

// AddReportIssued note un rapport produit et laisse sa ligne au journal d'audit, dans la
// même transaction.
func (s *Store) AddReportIssued(ctx context.Context, r ReportIssued) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := ts(s.now())
	if _, err := tx.ExecContext(ctx, `INSERT INTO report_issued (client_code, month, variant, lang, version, sha256, how, who, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.Client, r.Month, r.Variant, r.Lang, r.Version, r.SHA256, r.How, s.who, at); err != nil {
		return err
	}
	detail := fmt.Sprintf("%s, version %s, %s, version %d, %s, SHA-256 %s", r.Month, r.Variant, r.Lang, r.Version, r.How, r.SHA256)
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit (at, who, action, target, result, detail) VALUES (?, ?, ?, ?, ?, ?)`,
		at, s.who, "rapport mensuel", r.Client, ResultOK, detail); err != nil {
		return err
	}
	return tx.Commit()
}

// ReportsIssued : rapports produits pour un client ("" : tous), les plus récents d'abord.
func (s *Store) ReportsIssued(ctx context.Context, client string) ([]ReportIssued, error) {
	q := `SELECT id, client_code, month, variant, lang, version, sha256, how, who, at FROM report_issued`
	var args []any
	if client != "" {
		q += ` WHERE client_code = ?`
		args = append(args, client)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportIssued
	for rows.Next() {
		var r ReportIssued
		var at string
		if err := rows.Scan(&r.ID, &r.Client, &r.Month, &r.Variant, &r.Lang, &r.Version, &r.SHA256, &r.How, &r.Who, &at); err != nil {
			return nil, err
		}
		r.At = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}
