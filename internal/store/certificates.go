package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Certificate est un certificat de PRA importé (EVO-22, lot 3), vérifié avant d'être
// gardé : signature, clé du poste, bucket et poste, date.
type Certificate struct {
	Digest      string // pra.Digest : SHA-256 des octets signés
	Bucket      string
	RunID       string
	Number      string
	Fingerprint string // clé de signature du poste
	Result      string // ok | partial
	TestedAt    time.Time
	IssuedAt    time.Time
	ImportedAt  time.Time
	Signed      []byte // fichier importé, tel quel
}

// ErrCertificateSeen : certificat, ou test de restauration, déjà importé.
var ErrCertificateSeen = errors.New("certificat déjà importé")

// AddCertificate garde un certificat vérifié. Un même test (run_id) ou un même
// certificat (empreinte) ne s'importe qu'une fois.
func (s *Store) AddCertificate(ctx context.Context, c Certificate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM pra_certificates WHERE digest = ? OR (bucket = ? AND run_id = ?)`, c.Digest, c.Bucket, c.RunID).Scan(&one)
	if err == nil {
		return ErrCertificateSeen
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO pra_certificates (digest, bucket, run_id, number, fingerprint, result, tested_at, issued_at, imported_at, signed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.Digest, c.Bucket, c.RunID, c.Number, c.Fingerprint, c.Result,
		ts(c.TestedAt), ts(c.IssuedAt), ts(s.now()), c.Signed); err != nil {
		return err
	}
	return tx.Commit()
}

// CertificateSeen dit si un test de restauration d'un bucket a déjà son certificat.
func (s *Store) CertificateSeen(ctx context.Context, bucket, runID string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM pra_certificates WHERE bucket = ? AND run_id = ?`, bucket, runID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Certificates renvoie les certificats d'un bucket, le test le plus récent d'abord,
// sans le fichier signé (voir Certificate).
func (s *Store) Certificates(ctx context.Context, bucket string) ([]Certificate, error) {
	return s.certificates(ctx, false, `WHERE bucket = ?`, bucket)
}

// LastCertificates renvoie le certificat le plus récent (date du test) de chaque
// bucket qui en a un, sans le fichier signé.
func (s *Store) LastCertificates(ctx context.Context) (map[string]Certificate, error) {
	all, err := s.certificates(ctx, false, ``)
	if err != nil {
		return nil, err
	}
	out := map[string]Certificate{}
	for _, c := range all {
		if _, ok := out[c.Bucket]; !ok {
			out[c.Bucket] = c
		}
	}
	return out, nil
}

// Certificate renvoie un certificat d'un bucket, fichier signé compris.
func (s *Store) Certificate(ctx context.Context, bucket, digest string) (Certificate, error) {
	cs, err := s.certificates(ctx, true, `WHERE bucket = ? AND digest = ?`, bucket, digest)
	if err != nil {
		return Certificate{}, err
	}
	if len(cs) == 0 {
		return Certificate{}, ErrNotFound
	}
	return cs[0], nil
}

func (s *Store) certificates(ctx context.Context, signed bool, where string, args ...any) ([]Certificate, error) {
	col := `x''`
	if signed {
		col = `signed`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT digest, bucket, run_id, number, fingerprint, result, tested_at, issued_at, imported_at, `+col+`
		FROM pra_certificates `+where+` ORDER BY tested_at DESC, rowid DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Certificate
	for rows.Next() {
		var c Certificate
		var t, i, im string
		if err := rows.Scan(&c.Digest, &c.Bucket, &c.RunID, &c.Number, &c.Fingerprint, &c.Result, &t, &i, &im, &c.Signed); err != nil {
			return nil, err
		}
		c.TestedAt, c.IssuedAt, c.ImportedAt = parseTS(t), parseTS(i), parseTS(im)
		if !signed {
			c.Signed = nil
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
