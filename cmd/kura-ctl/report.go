package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/rapport"
	"github.com/E-C-G/kura-ctl/internal/secrets"
	"github.com/E-C-G/kura-ctl/internal/store"
	"golang.org/x/term"
)

// runReport : kura-ctl report, le rapport mensuel d'un client (ou de tous, en zip) sans
// ouvrir la console. Il ne lit que la base, jamais Wasabi ; la version interne
// demande le mot de passe maître. Le PDF
// est celui que produirait la console le même jour avec les mêmes données.
func runReport(args []string, stdout, stderr io.Writer, now time.Time) int {
	def, _ := os.UserConfigDir()
	fs := flag.NewFlagSet("kura-ctl report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", filepath.Join(def, "kura-ctl"), "dossier de données (base)")
	client := fs.String("client", "", "code du client")
	month := fs.String("month", "", "mois AAAA-MM (par défaut : le mois précédent)")
	internal := fs.Bool("internal", false, "version interne (coût Wasabi, marge, clés, notes de poste)")
	lang := fs.String("lang", "fr", "langue : fr ou en")
	all := fs.Bool("all", false, "version client de tous les clients du mois, dans un zip")
	out := fs.String("o", "", "fichier produit (par défaut : <code client>-<mois>.pdf, ou rapports-<mois>.zip avec --all)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage : kura-ctl report --client ACME --month 2026-11 [--internal] [--lang fr|en] [-o rapport.pdf]")
		fmt.Fprintln(stderr, "        kura-ctl report --all --month 2026-11 [--lang fr|en] [-o rapports.zip]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, "Rien n'a été produit :", err); return 1 }
	if fs.NArg() > 0 {
		return fail(fmt.Errorf("argument inattendu %q", fs.Arg(0)))
	}
	l := strings.ToLower(strings.TrimSpace(*lang))
	if l != "fr" && l != "en" {
		return fail(fmt.Errorf("langue %q : fr ou en", *lang))
	}
	m := rapport.Previous(now)
	if *month != "" {
		var err error
		if m, err = rapport.ParseMonth(*month); err != nil {
			return fail(err)
		}
	}
	switch {
	case *all && *client != "":
		return fail(errors.New("--all et --client s'excluent"))
	case *all && *internal:
		return fail(errors.New("la version interne n'est jamais produite pour tous les clients : la demander client par client"))
	case !*all && *client == "":
		return fail(errors.New("--client ou --all attendu"))
	}
	if _, err := os.Stat(filepath.Join(*dataDir, "kura-ctl.db")); err != nil {
		return fail(fmt.Errorf("base introuvable dans %s (option --data)", *dataDir))
	}
	st, err := store.Open(filepath.Join(*dataDir, "kura-ctl.db"))
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	ctx := context.Background()
	var data []byte
	var name, what string
	if *all {
		zip, done, err := rapport.ProduceMonth(ctx, st, m, fiche.Lang(l), now, "commande")
		if err != nil {
			return fail(err)
		}
		data, name, what = zip, rapport.ZipName(m), fmt.Sprintf("%d rapport(s) client", len(done))
	} else {
		v := rapport.ForClient
		if *internal {
			// La version interne (coûts, marge, clés, notes) demande le mot de passe
			// maître, comme dans la console : sans lui, rien n'est produit ni noté.
			if err := reportUnlock(stderr); err != nil {
				return fail(err)
			}
			v = rapport.Internal
		}
		p, err := rapport.Produce(ctx, st, strings.TrimSpace(*client), m, v, fiche.Lang(l), now, "commande")
		if errors.Is(err, store.ErrNoClient) {
			return fail(fmt.Errorf("client %q inconnu de la console", *client))
		}
		if err != nil {
			return fail(err)
		}
		data, name = p.PDF, p.Name
		what = fmt.Sprintf("version %s, version %d, SHA-256 %s", v, p.Version, p.SHA256)
	}
	if *out != "" {
		name = *out
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		return fail(err)
	}
	fmt.Fprintf(stdout, "%s écrit (%s), noté au journal d'audit.\n", name, what)
	return 0
}

// reportUnlock : mot de passe maître lu sur le terminal, sans écho, et vérifié par le
// coffre de la console. Remplacé dans les tests.
var reportUnlock = func(stderr io.Writer) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("--internal demande le mot de passe maître, saisi au terminal")
	}
	fmt.Fprint(stderr, "Mot de passe maître : ")
	pw, err := term.ReadPassword(fd)
	fmt.Fprintln(stderr)
	if err != nil {
		return fmt.Errorf("mot de passe maître illisible : %w", err)
	}
	if _, err := secrets.System().Unlock(string(pw)); err != nil {
		return errors.New("mot de passe maître refusé : version interne non produite")
	}
	return nil
}
