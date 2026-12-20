package web

import (
	"net/http"
	"regexp"

	"github.com/E-C-G/kura-ctl/internal/store"
)

// posteNamePattern : nom d'hôte d'un poste (Windows : 15 caractères au plus ; Linux : un
// libellé DNS), celui que kura-agent inscrit dans ses certificats de PRA.
var posteNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// posteNameSubmit change le nom du poste d'un bucket. Rien n'est écrit chez Wasabi : le
// nom sert à vérifier les certificats de PRA et s'imprime sur les documents du poste.
func (s *Server) posteNameSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	back := "/buckets/" + b.Name + "#onglet-poste"
	name := trim(r, "poste")
	if !posteNamePattern.MatchString(name) {
		s.flash(r, "Nom du poste inchangé : nom invalide (lettres, chiffres, points, tirets et soulignés, 63 caractères au plus).")
		redirect(w, r, back)
		return
	}
	if !confirmed(r, b) {
		s.flash(r, "Nom du poste inchangé : pour confirmer, retaper exactement le nom du bucket.")
		redirect(w, r, back)
		return
	}
	if name == b.Poste {
		s.flash(r, "Aucun changement.")
		redirect(w, r, back)
		return
	}
	if err := s.Store.SetBucketPoste(ctx, b.Name, name); err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "nom du poste modifié", b.Name, store.ResultOK, orDash(b.Poste)+" → "+name)
	msg := "Nom du poste enregistré : " + name + ". Les certificats de PRA de ce poste peuvent être importés de nouveau."
	if b.Poste != "" {
		msg += " La fiche de restauration imprimée avec l'ancien nom est à réimprimer."
	}
	s.flash(r, msg)
	redirect(w, r, back)
}
