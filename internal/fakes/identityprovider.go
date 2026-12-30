package fakes

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"
)

// IdentityProvider is an OIDC provider that signs everyone in at once, as the person
// described in Claims.
type IdentityProvider struct {
	*httptest.Server
	Claims   map[string]any
	Tamper   func(claims map[string]any) // tampers with the ID token for tests
	WrongKey bool                        // signs with a foreign key
	Metadata map[string]any              // additional entries in the discovery document
	Logouts  []url.Values                // sign-outs that arrived here

	key   *rsa.PrivateKey
	codes map[string]url.Values
}

func NewIdentityProvider() *IdentityProvider {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	p := &IdentityProvider{key: key, codes: map[string]url.Values{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		metadata := map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize",
			"token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"}}
		maps.Copy(metadata, p.Metadata)
		answer(w, metadata)
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "1",
			"n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		code, params := rand.Text(), r.URL.Query()
		p.codes[code] = params
		http.Redirect(w, r, params.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {params.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("/token", p.token)
	mux.HandleFunc("/logout", func(w http.ResponseWriter, r *http.Request) {
		p.Logouts = append(p.Logouts, r.URL.Query())
		http.Redirect(w, r, r.URL.Query().Get("post_logout_redirect_uri"), http.StatusFound)
	})
	p.Server = httptest.NewServer(mux)
	return p
}

func (p *IdentityProvider) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	params, known := p.codes[r.Form.Get("code")]
	delete(p.codes, r.Form.Get("code"))
	challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
	if !known || encode(challenge[:]) != params.Get("code_challenge") {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	claims := map[string]any{"iss": p.URL, "aud": params.Get("client_id"), "nonce": params.Get("nonce"),
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
	for name, value := range p.Claims {
		claims[name] = value
	}
	if p.Tamper != nil {
		p.Tamper(claims)
	}
	answer(w, map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": p.sign(claims)})
}

// LogoutToken is the message with which a provider announces a sign-out. edit
// tampers with it for tests.
func (p *IdentityProvider) LogoutToken(claims map[string]any, edit func(claims map[string]any)) string {
	token := map[string]any{"iss": p.URL, "aud": "indexer", "iat": time.Now().Unix(), "exp": time.Now().Add(2 * time.Minute).Unix(),
		"jti": rand.Text(), "events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}}}
	maps.Copy(token, claims)
	if edit != nil {
		edit(token)
	}
	return p.sign(token)
}

func (p *IdentityProvider) sign(claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "1"})
	body, _ := json.Marshal(claims)
	content := strings.Join([]string{encode(header), encode(body)}, ".")
	hash := sha256.Sum256([]byte(content))
	key := p.key
	if p.WrongKey {
		key, _ = rsa.GenerateKey(rand.Reader, 2048)
	}
	signature, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	return content + "." + encode(signature)
}

func encode(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

func answer(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}
