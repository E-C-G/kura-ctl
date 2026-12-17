package web

// Configuration modifiée sur le poste (kura-agent config apply, éditeur de l'icône) sans
// que la console le sache : import du texte relevé sur le poste, avec aperçu des
// différences et confirmation ; retour vers le poste par config apply --expect-sha256.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// posteSync : la configuration de la console face à celle connue sur le poste.
type posteSync struct {
	SHA      string    // empreinte de la configuration de la console
	PosteSHA string    // empreinte connue sur le poste ; vide : inconnue
	PosteAt  time.Time // date où elle a été relevée ou installée
}

// Known : la console sait ce qui est installé sur le poste.
func (p posteSync) Known() bool { return p.PosteSHA != "" }

// Pending : la configuration de la console diffère de celle du poste (modifiée dans la
// console, pas encore appliquée).
func (p posteSync) Pending() bool { return p.Known() && p.PosteSHA != p.SHA }

func syncOf(pc store.PosteConfig) posteSync {
	return posteSync{SHA: poste.TextSHA256(pc.YAML), PosteSHA: pc.PosteSHA, PosteAt: pc.PosteAt}
}

// applyCommand : commande qui installe config.yaml sur le poste, refusée si la
// configuration du poste a changé depuis qu'elle est connue de la console.
func applyCommand(p store.Platform, posteSHA string) string {
	cmd := "kura-agent config apply config.yaml"
	if p.Linux() {
		cmd = "sudo " + cmd
	}
	if posteSHA != "" {
		cmd += " --expect-sha256 " + posteSHA
	}
	return cmd
}

// readCommand : comment relever la configuration installée sur le poste.
func readCommand(p store.Platform) string {
	if p.Linux() {
		return "sudo cat /etc/kura/config.yaml"
	}
	return `type C:\ProgramData\Kura\config.yaml`
}

type posteImport struct {
	Bucket    store.Bucket
	YAML      string
	Platform  store.Platform
	Platforms []store.Platform
	ReadCmd   string
	// Aperçu (texte vérifié) :
	Preview        bool
	Err            string
	Checked        poste.Checked
	Diff           []poste.DiffLine
	Added, Removed int
	SHA            string // empreinte du texte importé
	Base           string // empreinte de la configuration de la console au moment de l'aperçu
	HasConsole     bool   // une configuration existe déjà dans la console
	ConsoleAt      time.Time
}

func (s *Server) posteImportPage(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.Bucket(r.Context(), r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := platformOr(b)
	d := posteImport{Bucket: b, Platform: p, Platforms: store.Platforms, ReadCmd: readCommand(p)}
	s.render(w, r, "poste_import", view{Title: "Importer la configuration du poste · " + b.Name, Nav: "buckets", Data: d})
}

// consoleSHA : empreinte de la configuration de la console, « aucune » sans configuration.
func consoleSHA(pc store.PosteConfig, err error) string {
	if err != nil {
		return "aucune"
	}
	return poste.TextSHA256(pc.YAML)
}

func (s *Server) posteImportSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	text := poste.Normalize(r.PostFormValue("yaml"))
	platform := store.Platform(r.PostFormValue("platform"))
	if !platform.Valid() {
		platform = platformOr(b)
	}
	d := posteImport{Bucket: b, YAML: text, Platform: platform, Platforms: store.Platforms, ReadCmd: readCommand(platform)}
	show := func(msg string) {
		d.Err = msg
		s.render(w, r, "poste_import", view{Title: "Importer la configuration du poste · " + b.Name, Nav: "buckets", Data: d})
	}
	if strings.TrimSpace(text) == "" {
		show("Rien à importer : coller la configuration relevée sur le poste.")
		return
	}
	if d.Checked, err = poste.CheckFor(text, b, platform); err != nil {
		show("Configuration non importée, rien n'a changé dans la console : " + err.Error())
		return
	}
	cur, curErr := s.Store.PosteConfig(ctx, b.Name)
	if curErr != nil && !errors.Is(curErr, store.ErrNotFound) {
		s.fail(w, r, curErr)
		return
	}
	d.Preview, d.SHA, d.Base = true, poste.TextSHA256(text), consoleSHA(cur, curErr)
	d.HasConsole, d.ConsoleAt = curErr == nil, cur.UpdatedAt
	d.Diff = poste.Diff(cur.YAML, text)
	d.Added, d.Removed = poste.DiffStats(d.Diff)
	if r.PostFormValue("etape") != "confirmer" {
		show("")
		return
	}
	if r.PostFormValue("base") != d.Base {
		show("La configuration de la console a changé depuis l'aperçu : vérifier les différences ci-dessous, à jour, puis confirmer à nouveau.")
		return
	}
	if !confirmed(r, b) {
		show("Pour confirmer, retaper exactement le nom du bucket.")
		return
	}
	if err := s.Store.ImportPosteConfig(ctx, b.Name, platform, text, d.SHA); err != nil {
		s.fail(w, r, err)
		return
	}
	detail := fmt.Sprintf("%s, empreinte du poste %s, +%d −%d lignes par rapport à la console", platform.Label(), short(d.SHA), d.Added, d.Removed)
	if d.HasConsole && d.Added+d.Removed > 0 {
		// La version remplacée peut contenir des modifications pas encore appliquées : elle
		// reste lisible dans le journal (aucun secret : refusés dans la configuration).
		detail += " ; version de la console remplacée :\n" + cur.YAML
	}
	_ = s.Store.Audit(ctx, "configuration du poste importée", b.Name, store.ResultOK, detail)
	s.flash(r, "Configuration du poste importée : la console et le poste sont d'accord.")
	redirect(w, r, "/buckets/"+b.Name+"/poste")
}

// posteDownload : config.yaml de la console, à appliquer sur le poste (config apply).
func (s *Server) posteDownload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pc, err := s.Store.PosteConfig(ctx, b.Name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if _, err := poste.Check(pc.YAML, b); err != nil {
		http.Error(w, "Configuration du poste à corriger dans la console avant de l'appliquer : "+err.Error(), http.StatusConflict)
		return
	}
	// Texte tel qu'enregistré (LF), comme dans le paquet d'installation.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="config.yaml"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(pc.YAML))
}

// posteApplied : l'éditeur déclare la configuration de la console appliquée sur le poste.
func (s *Server) posteApplied(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pc, err := s.Store.PosteConfig(ctx, b.Name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sha := poste.TextSHA256(pc.YAML)
	if r.PostFormValue("sha") != sha {
		s.flash(r, "Rien n'a été noté : la configuration de la console a changé depuis l'affichage de la page.")
		redirect(w, r, "/buckets/"+b.Name+"/poste")
		return
	}
	if !confirmed(r, b) {
		s.flash(r, "Rien n'a été noté : pour confirmer, retaper exactement le nom du bucket.")
		redirect(w, r, "/buckets/"+b.Name+"/poste")
		return
	}
	if err := s.Store.SetPosteSHA(ctx, b.Name, sha); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "configuration du poste appliquée sur le poste", b.Name, store.ResultOK,
		"déclaré dans la console, empreinte "+short(sha)+" (config apply sur le poste)")
	s.flash(r, "Configuration notée comme appliquée sur le poste.")
	redirect(w, r, "/buckets/"+b.Name+"/poste")
}
