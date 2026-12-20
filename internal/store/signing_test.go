package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSigningKeys(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_ = s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	if err := s.ImportBucket(ctx, Bucket{Name: "acme-srv01", Region: "eu-central-1", ClientCode: "acme"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	if err := s.AddSigningKey(ctx, SigningKey{Fingerprint: "SHA256:a", Bucket: "acme-srv01", PublicKey: "pa", Origin: SigningFromInstall, AccessKeyID: "AK1"}); err != nil {
		t.Fatal(err)
	}
	// Une empreinte ne s'enregistre qu'une fois.
	if err := s.AddSigningKey(ctx, SigningKey{Fingerprint: "SHA256:a", Bucket: "acme-srv01", PublicKey: "pa", Origin: SigningFromKey}); err == nil {
		t.Fatal("empreinte en double acceptée")
	}
	old, err := s.ActivateSigningKey(ctx, "acme-srv01", "SHA256:a")
	if err != nil || old != "" {
		t.Fatalf("%q %v", old, err)
	}
	// Une clé déjà active ne se réactive pas (second téléchargement).
	if _, err := s.ActivateSigningKey(ctx, "acme-srv01", "SHA256:a"); !errors.Is(err, ErrSigningState) {
		t.Fatalf("réactivation : %v", err)
	}
	if _, err := s.ActivateSigningKey(ctx, "acme-srv01", "SHA256:zz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inconnue : %v", err)
	}
	now = now.Add(time.Hour)
	_ = s.AddSigningKey(ctx, SigningKey{Fingerprint: "SHA256:b", Bucket: "acme-srv01", PublicKey: "pb", Origin: SigningFromSigning})
	// En attente : la clé active reste en service.
	ks, _ := s.SigningKeys(ctx, "acme-srv01")
	if len(ks) != 2 || ks[0].Fingerprint != "SHA256:b" || ks[0].Status != SigningPending || ks[1].Status != SigningActive {
		t.Fatalf("%+v", ks)
	}
	now = now.Add(time.Minute)
	old, err = s.ActivateSigningKey(ctx, "acme-srv01", "SHA256:b")
	if err != nil || old != "SHA256:a" {
		t.Fatalf("%q %v", old, err)
	}
	ks, _ = s.SigningKeys(ctx, "acme-srv01")
	if ks[0].Status != SigningActive || !ks[0].ActivatedAt.Equal(now) || ks[1].Status != SigningReplaced || !ks[1].ReplacedAt.Equal(now) ||
		!ks[1].ActivatedAt.Equal(now.Add(-time.Hour-time.Minute)) || ks[1].AccessKeyID != "AK1" || ks[0].Origin != SigningFromSigning {
		t.Fatalf("%+v", ks)
	}
	// Révocation d'une clé remplacée, puis refus d'une seconde révocation.
	if err := s.RevokeSigningKey(ctx, "acme-srv01", "SHA256:a"); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeSigningKey(ctx, "acme-srv01", "SHA256:a"); !errors.Is(err, ErrSigningState) {
		t.Fatalf("seconde révocation : %v", err)
	}
	if err := s.RevokeSigningKey(ctx, "autre", "SHA256:b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("autre bucket : %v", err)
	}
	ks, _ = s.SigningKeys(ctx, "acme-srv01")
	if ks[1].Status != SigningRevoked || !ks[1].RevokedAt.Equal(now) || ks[0].Status != SigningActive {
		t.Fatalf("%+v", ks)
	}
	// Une clé révoquée en attente ne s'active plus au téléchargement.
	_ = s.AddSigningKey(ctx, SigningKey{Fingerprint: "SHA256:c", Bucket: "acme-srv01", PublicKey: "pc", Origin: SigningFromKey})
	_ = s.RevokeSigningKey(ctx, "acme-srv01", "SHA256:c")
	if _, err := s.ActivateSigningKey(ctx, "acme-srv01", "SHA256:c"); !errors.Is(err, ErrSigningState) {
		t.Fatalf("activation d'une révoquée : %v", err)
	}
}
