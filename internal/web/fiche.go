package web

// EVO-07 : fiche de restauration par poste (page imprimable et Markdown, en français ou
// en anglais), consigne de garde des clés privées et ses fichiers témoins, champs
// complémentaires du poste. Tout se fait hors ligne : rien n'est lu ni écrit chez
// Wasabi ni sur le poste.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// setEditor : contact de l'éditeur imprimé sur les fiches (réglages).
const setEditor = "fiche_editor"

// ficheView : la fiche sur la page du bucket.
type ficheView struct {
	Blocked   string // fiche refusée (configuration absente ou à corriger)
	NoConfig  bool   // configuration absente : l'importer d'abord
	Encrypted bool   // consigne de garde des clés à remettre
	Witnesses []fiche.Key
	Notes     store.PosteNotes
}

func (s *Server) ficheFor(ctx context.Context, b store.Bucket) ficheView {
	v := ficheView{}
	v.Notes, _ = s.Store.PosteNotes(ctx, b.Name)
	in, err := s.ficheInput(ctx, b, fiche.FR)
	if err != nil {
		v.Blocked, v.NoConfig = err.Error(), errors.Is(err, fiche.ErrNoConfig)
		return v
	}
	for _, k := range fiche.Keys(in.Checked.Config) {
		v.Encrypted = true
		if k.Type == "age" {
			v.Witnesses = append(v.Witnesses, k)
		}
	}
	return v
}

// ficheInput : ce que la console sait du poste. Refus si la configuration du poste est
// absente (installé avant l'import, lot 6) ou refusée par les règles actuelles.
func (s *Server) ficheInput(ctx context.Context, b store.Bucket, lang fiche.Lang) (fiche.Input, error) {
	pc, err := s.Store.PosteConfig(ctx, b.Name)
	if errors.Is(err, store.ErrNotFound) {
		return fiche.Input{}, fiche.ErrNoConfig
	}
	if err != nil {
		return fiche.Input{}, err
	}
	checked, err := poste.Check(pc.YAML, b)
	if err != nil {
		return fiche.Input{}, fmt.Errorf("configuration du poste à corriger avant la fiche : %w", err)
	}
	in := fiche.Input{Bucket: b, Config: pc, Checked: checked, Now: s.now(), Lang: lang}
	if b.SettingsJSON != "" {
		var st wasabi.Settings
		if json.Unmarshal([]byte(b.SettingsJSON), &st) == nil {
			if st.ReadAt.IsZero() {
				st.ReadAt = b.AuditedAt
			}
			in.Settings = &st
		}
	}
	if in.Keys, err = s.Store.Keys(ctx, b.Name); err != nil {
		return fiche.Input{}, err
	}
	if in.Notes, err = s.Store.PosteNotes(ctx, b.Name); err != nil {
		return fiche.Input{}, err
	}
	in.Editor, _ = s.Store.Setting(ctx, setEditor, "")
	if cs, err := s.Store.Clients(ctx); err == nil {
		for _, c := range cs {
			if c.Code == b.ClientCode {
				in.ClientName = c.Name
			}
		}
	}
	// Compte Wasabi : seulement s'il est déjà connu (aucun appel à Wasabi pour la fiche).
	if o := s.current(); o != nil {
		o.mu.Lock()
		if o.id != nil {
			in.AccountID = o.id.AccountID
		}
		o.mu.Unlock()
	}
	return in, nil
}

// ficheDoc : la fiche ou la consigne, selon kind.
func (s *Server) ficheDoc(ctx context.Context, b store.Bucket, kind string, lang fiche.Lang) (fiche.Doc, fiche.Input, error) {
	in, err := s.ficheInput(ctx, b, lang)
	if err != nil {
		return fiche.Doc{}, in, err
	}
	var d fiche.Doc
	if kind == "consigne" {
		d, err = fiche.Consigne(in)
	} else {
		d, err = fiche.Build(in)
	}
	return d, in, err
}

type fichePage struct {
	Bucket  store.Bucket
	Kind    string // fiche ou consigne
	Lang    fiche.Lang
	Other   fiche.Lang
	Doc     fiche.Doc
	Blocked string
	NoCfg   bool
}

func kindLabel(kind string) string {
	if kind == "consigne" {
		return "consigne de garde des clés"
	}
	return "fiche de restauration"
}

// fichePageHandler : page imprimable (fiche ou consigne). L'affichage, qui sert à
// l'impression, est noté au journal avec l'empreinte de ce qui est décrit.
func (s *Server) fichePageHandler(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		b, err := s.Store.Bucket(ctx, r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		lang := fiche.ParseLang(r.URL.Query().Get("langue"))
		p := fichePage{Bucket: b, Kind: kind, Lang: lang, Other: map[fiche.Lang]fiche.Lang{fiche.FR: fiche.EN, fiche.EN: fiche.FR}[lang]}
		title := strings.ToUpper(kindLabel(kind)[:1]) + kindLabel(kind)[1:] + " · " + b.Name
		d, _, err := s.ficheDoc(ctx, b, kind, lang)
		if err != nil {
			p.Blocked, p.NoCfg = err.Error(), errors.Is(err, fiche.ErrNoConfig)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			s.render(w, r, "fiche", view{Title: title, Nav: "buckets", Data: p})
			return
		}
		p.Doc = d
		_ = s.Store.Audit(ctx, kindLabel(kind)+" affichée pour impression", b.Name, store.ResultOK,
			fmt.Sprintf("%s, empreinte %s", lang.Label(), d.Fingerprint))
		s.render(w, r, "fiche", view{Title: title, Nav: "buckets", Data: p})
	}
}

// ficheMarkdown : téléchargement en Markdown (fiche ou consigne), noté au journal.
func (s *Server) ficheMarkdown(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		b, err := s.Store.Bucket(ctx, r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		lang := fiche.ParseLang(r.URL.Query().Get("langue"))
		d, _, err := s.ficheDoc(ctx, b, kind, lang)
		if err != nil {
			http.Error(w, "Rien n'a été téléchargé : "+err.Error(), http.StatusConflict)
			return
		}
		prefix := map[string]string{"fiche": "fiche-restauration", "consigne": "consigne-cles"}[kind]
		if lang == fiche.EN {
			prefix = map[string]string{"fiche": "restore-sheet", "consigne": "key-custody"}[kind]
		}
		file := fmt.Sprintf("%s-%s-%s.md", prefix, b.Name, s.now().Format("20060102"))
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
		_, _ = w.Write([]byte(d.Markdown()))
		_ = s.Store.Audit(ctx, kindLabel(kind)+" téléchargée (Markdown)", b.Name, store.ResultOK,
			fmt.Sprintf("%s, empreinte %s", lang.Label(), d.Fingerprint))
	}
}

// ficheWitness : fichier témoin de la clé age numéro n, chiffré pour elle seule.
func (s *Server) ficheWitness(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		http.NotFound(w, r)
		return
	}
	in, err := s.ficheInput(ctx, b, fiche.FR)
	if err != nil {
		http.Error(w, "Rien n'a été téléchargé : "+err.Error(), http.StatusConflict)
		return
	}
	name, data, err := fiche.Witness(in.Checked.Config, n)
	if err != nil {
		http.Error(w, "Rien n'a été téléchargé : "+err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(data)
	_ = s.Store.Audit(ctx, "fichier témoin de la consigne téléchargé", b.Name, store.ResultOK,
		fmt.Sprintf("%s, clé age n° %d, empreinte %s", name, n, fiche.Fingerprint(in)))
}

// noteFields : champs complémentaires du poste, dans l'ordre du formulaire.
var noteFields = []struct{ key, label string }{
	{"contact_name", "contact chez le client"},
	{"contact_phone", "téléphone du contact"},
	{"key_holders", "détenteurs des clés privées"},
	{"key_locations", "où ils les gardent"},
	{"restore_notes", "remarques de restauration"},
}

func notesFrom(r *http.Request) store.PosteNotes {
	v := func(k string) string { return strings.TrimSpace(strings.ReplaceAll(r.PostFormValue(k), "\r\n", "\n")) }
	return store.PosteNotes{ContactName: v("contact_name"), ContactPhone: v("contact_phone"), KeyHolders: v("key_holders"),
		KeyLocations: v("key_locations"), RestoreNotes: v("restore_notes")}
}

func noteValue(n store.PosteNotes, key string) string {
	return map[string]string{"contact_name": n.ContactName, "contact_phone": n.ContactPhone, "key_holders": n.KeyHolders,
		"key_locations": n.KeyLocations, "restore_notes": n.RestoreNotes}[key]
}

// ficheNotesSubmit : champs complémentaires du poste. Nom du bucket à retaper ; un
// texte qui ressemble à un secret est refusé ; une ligne d'audit nomme les champs
// changés.
func (s *Server) ficheNotesSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := "/buckets/" + b.Name + "#fiche"
	n := notesFrom(r)
	for _, f := range noteFields {
		if err := fiche.CheckNote(f.label, noteValue(n, f.key)); err != nil {
			s.flash(r, "Rien n'a été enregistré : "+err.Error()+".")
			redirect(w, r, back)
			return
		}
	}
	if !confirmed(r, b) {
		s.flash(r, "Rien n'a été enregistré : pour confirmer, retaper exactement le nom du bucket.")
		redirect(w, r, back)
		return
	}
	old, err := s.Store.PosteNotes(ctx, b.Name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var changed []string
	for _, f := range noteFields {
		if noteValue(old, f.key) != noteValue(n, f.key) {
			changed = append(changed, f.label)
		}
	}
	if len(changed) == 0 {
		s.flash(r, "Aucun changement.")
		redirect(w, r, back)
		return
	}
	if err := s.Store.SavePosteNotes(ctx, b.Name, n); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "champs de la fiche de restauration modifiés", b.Name, store.ResultOK, strings.Join(changed, ", "))
	s.flash(r, "Champs de la fiche enregistrés : la fiche imprimée avant ce changement est à réimprimer.")
	redirect(w, r, back)
}

// editorSubmit : contact de l'éditeur imprimé sur les fiches.
func (s *Server) editorSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("editor"), "\r\n", "\n"))
	if err := fiche.CheckNote("contact de l'éditeur", v); err != nil {
		s.render(w, r, "settings", view{Title: "Réglages", Nav: "settings", Error: "Rien n'a été enregistré : " + err.Error() + ".", Data: s.settingsData(ctx)})
		return
	}
	if err := s.Store.SetSetting(ctx, setEditor, v); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "réglages", "contact de l'éditeur", store.ResultOK, "imprimé sur les fiches de restauration")
	s.flash(r, "Contact de l'éditeur enregistré.")
	redirect(w, r, "/settings")
}
