// Package healthchecks lit l'état des checks d'un projet healthchecks.io (EVO-05),
// avec une clé API en lecture seule.
//
// La console n'envoie aucun ping et ne modifie aucun check. Une clé en lecture et
// écriture est refusée : avec elle, l'API renvoie l'UUID et l'URL de ping de chaque
// check, qui suffisent à envoyer un faux succès. Avec une clé en lecture seule, l'API
// donne à la place le unique_key du check, qui ne permet pas de pinguer.
package healthchecks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// DefaultBase : adresse de l'API par défaut.
const DefaultBase = "https://healthchecks.io"

// Every : intervalle des relevés tant que la console est déverrouillée.
const Every = 10 * time.Minute

// États d'un check (champ status de l'API v3).
const (
	StatusNew    = "new"
	StatusUp     = "up"
	StatusGrace  = "grace"
	StatusDown   = "down"
	StatusPaused = "paused"
)

var (
	// ErrReadWrite : la clé donne l'UUID ou l'URL de ping des checks.
	ErrReadWrite = errors.New("clé en lecture et écriture refusée : créer une clé en lecture seule dans les réglages du projet healthchecks (Settings › API Access › Create read-only API key)")
	// ErrUnauthorized : clé refusée par healthchecks.
	ErrUnauthorized = errors.New("clé API refusée par healthchecks (401) : vérifier la clé en lecture seule du projet")
	// ErrRateLimited : trop d'appels.
	ErrRateLimited = errors.New("healthchecks limite les appels (429) : nouvel essai au prochain relevé")
)

// Check est un check tel que le donne une clé en lecture seule.
type Check struct {
	Name      string
	Slug      string
	Tags      string
	Status    string
	Started   bool
	LastPing  time.Time // zéro : jamais
	NextPing  time.Time // début du délai de grâce ; zéro : aucun attendu
	Timeout   int       // période en secondes (check simple) ; 0 pour un check cron
	Schedule  string    // expression cron ou OnCalendar ; vide pour un check simple
	TZ        string
	Grace     int // délai de grâce en secondes
	UniqueKey string
}

// Matches : le check porte le nom du bucket, par son slug ou son nom.
func (c Check) Matches(bucket string) bool {
	return bucket != "" && (c.Slug == bucket || c.Name == bucket)
}

// Client appelle l'API v3 de healthchecks.
type Client struct {
	Base string // adresse vérifiée par ValidateBase
	Key  string // clé API en lecture seule ; jamais journalisée
	HTTP *http.Client
}

// ValidateBase vérifie l'adresse de l'API : HTTPS seulement, sans identifiant, chemin
// ni paramètre. Renvoie l'adresse normalisée, sans « / » final.
func ValidateBase(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return DefaultBase, nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("adresse de l'API invalide : %v", err)
	case u.Scheme != "https":
		return "", errors.New("adresse de l'API : HTTPS obligatoire (https://…)")
	case u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		return "", errors.New("adresse de l'API : seulement https://<hôte>[:port], sans chemin ni identifiant")
	}
	base := "https://" + u.Host
	if !baseRe.MatchString(base) {
		return "", errors.New("adresse de l'API : nom d'hôte invalide")
	}
	return base, nil
}

// baseRe : adresse d'API admise, https://<hôte ou adresse IPv4>[:port].
var baseRe = regexp.MustCompile(`^https://[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?$`)

// ValidKey : forme d'une clé API healthchecks (32 caractères, lettres, chiffres, « _ » ou « - »).
func ValidKey(k string) bool {
	if len(k) < 20 || len(k) > 100 {
		return false
	}
	for _, r := range k {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

type apiCheck struct {
	Name      string  `json:"name"`
	Slug      string  `json:"slug"`
	Tags      string  `json:"tags"`
	Status    string  `json:"status"`
	Started   bool    `json:"started"`
	LastPing  *string `json:"last_ping"`
	NextPing  *string `json:"next_ping"`
	Timeout   int     `json:"timeout"`
	Schedule  string  `json:"schedule"`
	TZ        string  `json:"tz"`
	Grace     int     `json:"grace"`
	UniqueKey string  `json:"unique_key"`
}

// maxBody : taille maximale d'une réponse lue (quelques milliers de checks).
const maxBody = 8 << 20

// Checks renvoie les checks du projet de la clé. ErrReadWrite si la réponse
// contient l'UUID ou l'URL de ping d'un check : la clé n'est pas en lecture seule.
func (c *Client) Checks(ctx context.Context) ([]Check, error) {
	body, err := c.get(ctx, "/api/v3/checks/")
	if err != nil {
		return nil, err
	}
	return parseChecks(body)
}

// Flip est un changement d'état d'un check : passage à up (Up) ou à down.
type Flip struct {
	At time.Time
	Up bool
}

// ErrCheckNotFound : le check n'est plus dans le projet.
var ErrCheckNotFound = errors.New("check introuvable chez healthchecks")

// uniqueKeyRe : forme d'un unique_key (SHA-1 en hexadécimal).
var uniqueKeyRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ValidUniqueKey : forme d'un unique_key.
func ValidUniqueKey(k string) bool { return uniqueKeyRe.MatchString(k) }

// Flips renvoie les changements d'état d'un check (healthchecks les garde trois mois),
// le plus récent d'abord.
func (c *Client) Flips(ctx context.Context, uniqueKey string) ([]Flip, error) {
	if !uniqueKeyRe.MatchString(uniqueKey) {
		return nil, errors.New("unique_key invalide")
	}
	body, err := c.get(ctx, "/api/v3/checks/"+uniqueKey+"/flips/")
	if err != nil {
		return nil, err
	}
	var raw struct {
		Flips []struct {
			Timestamp string `json:"timestamp"`
			Up        int    `json:"up"`
		} `json:"flips"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("healthchecks : réponse illisible : %w", err)
	}
	out := make([]Flip, 0, len(raw.Flips))
	for _, f := range raw.Flips {
		at, err := time.Parse(time.RFC3339, f.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("healthchecks : date de changement illisible : %q", f.Timestamp)
		}
		out = append(out, Flip{At: at.UTC(), Up: f.Up == 1})
	}
	return out, nil
}

// get appelle un chemin de l'API et renvoie le corps d'une réponse 200.
func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	// L'adresse vient des réglages : seulement https://<hôte>[:port], contrôlé ici aussi.
	if !baseRe.MatchString(c.Base) {
		return nil, errors.New("adresse de l'API : HTTPS obligatoire, https://<hôte>[:port] sans chemin")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", c.Key)
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second, Transport: publicTransport()}
	}
	if hc.CheckRedirect == nil {
		// Aucune redirection suivie : la clé d'API ne part jamais vers une autre
		// adresse que celle des réglages.
		cp := *hc
		cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc = &cp
	}
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, ErrInternalAddress) {
			return nil, ErrInternalAddress
		}
		// L'erreur de net/http cite l'URL, jamais l'en-tête : la clé n'y est pas.
		return nil, fmt.Errorf("healthchecks injoignable : %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("healthchecks : réponse illisible : %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, ErrRateLimited
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrCheckNotFound
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, fmt.Errorf("healthchecks : réponse %d, redirection non suivie (corriger l'adresse de l'API)", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("healthchecks : réponse %d", resp.StatusCode)
	case len(body) > maxBody:
		return nil, errors.New("healthchecks : réponse trop grande")
	}
	return body, nil
}

// ErrInternalAddress : l'adresse de l'API se résout en adresse interne.
var ErrInternalAddress = errors.New("adresse de l'API : adresse interne refusée (bouclage, réseau privé ou lien local)")

// publicTransport : transport qui ne se connecte qu'à une adresse publique, contrôlée
// après la résolution du nom, à la connexion même. Derrière un mandataire
// (HTTPS_PROXY), c'est lui qui joint l'API : la connexion au mandataire n'est pas
// contrôlée.
func publicTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	proxy := t.Proxy
	plain := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	checked := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: refuseInternal}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if proxy != nil {
			if u, err := proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: addr}}); err == nil && u != nil {
				return plain.DialContext(ctx, network, addr)
			}
		}
		return checked.DialContext(ctx, network, addr)
	}
	return t
}

func refuseInternal(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	if InternalAddr(ip) {
		return ErrInternalAddress
	}
	return nil
}

// InternalAddr : adresse non publique (bouclage, privée, unique locale, lien local,
// non spécifiée, multidiffusion, partagée 100.64.0.0/10).
func InternalAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() || cgnat.Contains(ip)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func parseChecks(body []byte) ([]Check, error) {
	var raw struct {
		Checks []map[string]json.RawMessage `json:"checks"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("healthchecks : réponse illisible : %w", err)
	}
	out := make([]Check, 0, len(raw.Checks))
	for _, m := range raw.Checks {
		if _, ok := m["ping_url"]; ok {
			return nil, ErrReadWrite
		}
		if _, ok := m["uuid"]; ok {
			return nil, ErrReadWrite
		}
		b, _ := json.Marshal(m)
		var a apiCheck
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, fmt.Errorf("healthchecks : check illisible : %w", err)
		}
		if !uniqueKeyRe.MatchString(a.UniqueKey) {
			return nil, errors.New("healthchecks : check sans unique_key valable (API v3 attendue)")
		}
		out = append(out, Check{Name: a.Name, Slug: a.Slug, Tags: a.Tags, Status: a.Status, Started: a.Started,
			LastPing: parseTime(a.LastPing), NextPing: parseTime(a.NextPing), Timeout: a.Timeout,
			Schedule: a.Schedule, TZ: a.TZ, Grace: a.Grace, UniqueKey: a.UniqueKey})
	}
	return out, nil
}

func parseTime(s *string) time.Time {
	if s == nil || *s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}
