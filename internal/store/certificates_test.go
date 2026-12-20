package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestCertificates(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	_ = s.EnsureClient(ctx, Client{Code: "acme", Name: "Acme"})
	for _, n := range []string{"acme-srv01", "acme-srv02"} {
		if err := s.ImportBucket(ctx, Bucket{Name: n, Region: "eu-central-1", ClientCode: "acme"}); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	c1 := Certificate{Digest: "d1", Bucket: "acme-srv01", RunID: "verify-1", Number: "n1", Fingerprint: "SHA256:a", Result: "ok",
		TestedAt: at, IssuedAt: at.Add(time.Minute), Signed: []byte(`{"format":"kura-pra"}`)}
	if err := s.AddCertificate(ctx, c1); err != nil {
		t.Fatal(err)
	}
	// Même test, ou même certificat : refusés.
	dup := c1
	dup.Digest = "d2"
	if err := s.AddCertificate(ctx, dup); !errors.Is(err, ErrCertificateSeen) {
		t.Fatalf("même test : %v", err)
	}
	dup = c1
	dup.RunID = "verify-2"
	if err := s.AddCertificate(ctx, dup); !errors.Is(err, ErrCertificateSeen) {
		t.Fatalf("même certificat : %v", err)
	}
	// Le même identifiant de test sur un autre poste est un autre test.
	other := c1
	other.Digest, other.Bucket = "d3", "acme-srv02"
	if err := s.AddCertificate(ctx, other); err != nil {
		t.Fatal(err)
	}
	c4 := c1
	c4.Digest, c4.RunID, c4.TestedAt, c4.Result = "d4", "verify-4", at.Add(7*24*time.Hour), "partial"
	_ = s.AddCertificate(ctx, c4)
	if seen, err := s.CertificateSeen(ctx, "acme-srv01", "verify-1"); !seen || err != nil {
		t.Fatal(seen, err)
	}
	if seen, _ := s.CertificateSeen(ctx, "acme-srv01", "verify-9"); seen {
		t.Fatal("test inconnu vu")
	}
	cs, err := s.Certificates(ctx, "acme-srv01")
	if err != nil || len(cs) != 2 || cs[0].Digest != "d4" || cs[1].Signed != nil || !cs[1].TestedAt.Equal(at) || cs[1].ImportedAt.IsZero() {
		t.Fatalf("%+v %v", cs, err)
	}
	full, err := s.Certificate(ctx, "acme-srv01", "d1")
	if err != nil || !bytes.Equal(full.Signed, c1.Signed) || full.Fingerprint != "SHA256:a" {
		t.Fatalf("%+v %v", full, err)
	}
	if _, err := s.Certificate(ctx, "acme-srv02", "d1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("autre bucket : %v", err)
	}
	last, _ := s.LastCertificates(ctx)
	if len(last) != 2 || last["acme-srv01"].Digest != "d4" || last["acme-srv02"].Digest != "d3" {
		t.Fatalf("%+v", last)
	}
}
