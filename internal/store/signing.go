package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// États d'une clé de signature des certificats de PRA (EVO-22).
const (
	SigningPending  = "en_attente" // paquet généré, pas encore téléchargé
	SigningActive   = "active"     // clé en service sur le poste
	SigningReplaced = "remplacee"  // remplacée par une plus récente : vérifie les certificats antérieurs
	SigningRevoked  = "revoquee"   // révoquée : plus aucun certificat accepté
)

// Origines d'une clé de signature : le paquet qui l'a portée.
const (
	SigningFromInstall = "installation"
	SigningFromKey     = "cle"
	SigningFromSigning = "signature"
)

// SigningKey est la clé publique de signature des certificats de PRA d'un poste. La
// console ne garde jamais la clé privée.
type SigningKey struct {
	Fingerprint string // SHA256:… (pra.Fingerprint)
	Bucket      string
	PublicKey   string // clé publique Ed25519, base64
	Origin      string // SigningFrom…
	AccessKeyID string // clé Wasabi du même paquet ("" : paquet de signature seule)
	Status      string
	CreatedAt   time.Time
	ActivatedAt time.Time
	ReplacedAt  time.Time
	RevokedAt   time.Time
}

// ErrSigningState : changement d'état refusé (clé déjà révoquée, déjà activée…).
var ErrSigningState = errors.New("état de la clé de signature incompatible")

// AddSigningKey enregistre la clé publique d'un paquet généré, en attente de son
// téléchargement.
func (s *Store) AddSigningKey(ctx context.Context, k SigningKey) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO poste_signing_keys (fingerprint, bucket, public_key, origin, access_key_id, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, k.Fingerprint, k.Bucket, k.PublicKey, k.Origin, k.AccessKeyID, SigningPending, ts(s.now()))
	return err
}

// SigningKeys renvoie les clés de signature d'un bucket, les plus récentes d'abord.
func (s *Store) SigningKeys(ctx context.Context, bucket string) ([]SigningKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT fingerprint, bucket, public_key, origin, access_key_id, status, created_at,
		COALESCE(activated_at, ''), COALESCE(replaced_at, ''), COALESCE(revoked_at, '')
		FROM poste_signing_keys WHERE bucket = ? ORDER BY created_at DESC, rowid DESC`, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SigningKey
	for rows.Next() {
		var k SigningKey
		var c, a, r, v string
		if err := rows.Scan(&k.Fingerprint, &k.Bucket, &k.PublicKey, &k.Origin, &k.AccessKeyID, &k.Status, &c, &a, &r, &v); err != nil {
			return nil, err
		}
		k.CreatedAt, k.ActivatedAt, k.ReplacedAt, k.RevokedAt = parseTS(c), parseTS(a), parseTS(r), parseTS(v)
		out = append(out, k)
	}
	return out, rows.Err()
}

// ActivateSigningKey met en service une clé en attente (paquet téléchargé) : la clé
// active du bucket devient remplacée, à la même date. Renvoie l'empreinte remplacée
// ("" : aucune).
func (s *Store) ActivateSigningKey(ctx context.Context, bucket, fingerprint string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM poste_signing_keys WHERE bucket = ? AND fingerprint = ?`, bucket, fingerprint).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if status != SigningPending {
		return "", ErrSigningState
	}
	var old string
	err = tx.QueryRowContext(ctx, `SELECT fingerprint FROM poste_signing_keys WHERE bucket = ? AND status = ?`, bucket, SigningActive).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	now := ts(s.now())
	if _, err := tx.ExecContext(ctx, `UPDATE poste_signing_keys SET status = ?, replaced_at = ? WHERE bucket = ? AND status = ?`,
		SigningReplaced, now, bucket, SigningActive); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE poste_signing_keys SET status = ?, activated_at = ? WHERE fingerprint = ?`,
		SigningActive, now, fingerprint); err != nil {
		return "", err
	}
	return old, tx.Commit()
}

// RevokeSigningKey révoque une clé (quel que soit son état, sauf déjà révoquée) :
// aucun certificat signé par elle ne sera plus accepté.
func (s *Store) RevokeSigningKey(ctx context.Context, bucket, fingerprint string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE poste_signing_keys SET status = ?, revoked_at = ? WHERE bucket = ? AND fingerprint = ? AND status <> ?`,
		SigningRevoked, ts(s.now()), bucket, fingerprint, SigningRevoked)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM poste_signing_keys WHERE bucket = ? AND fingerprint = ?`, bucket, fingerprint).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrSigningState
	}
	return nil
}
