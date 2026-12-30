package server

import (
	"errors"
	"net/http"

	"newzdex/internal/store"
)

const loginAttempts = 15 // per address in five minutes

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type passwordChange struct {
	Old      string `json:"old"`
	Password string `json:"password"`
}

type newKey struct {
	Name   string `json:"name"`
	Manage bool   `json:"manage"`
}

type userInput struct {
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}

// session is everything the interface has to know at the start.
type session struct {
	Title         string      `json:"title"`
	Setup         bool        `json:"setup"`
	User          *store.User `json:"user"`
	SSO           string      `json:"sso"` // name of the provider, empty = off
	PasswordLogin bool        `json:"password_login"`
	AutoLogin     bool        `json:"auto_login"` // go straight to the provider
	Configured    bool        `json:"configured"`
}

func (s *Server) getSession(r *request) (any, error) {
	settings := s.store.Settings()
	setup, err := s.store.NeedsSetup()
	if err != nil {
		return nil, err
	}
	result := session{Title: settings.General.Title, Setup: setup, PasswordLogin: settings.OIDC.PasswordLogin,
		Configured: settings.Provider.Host != ""}
	if settings.OIDC.Enabled {
		result.SSO, result.AutoLogin = settings.OIDC.Name, settings.OIDC.AutoLogin
	}
	user, _, err := s.identify(r.Request)
	if err == nil {
		result.User = &user
	} else if !errors.Is(err, errSignIn) {
		return nil, err
	}
	return result, nil
}

func (s *Server) setup(r *request) (any, error) {
	input, err := decode[credentials](r)
	if err != nil {
		return nil, err
	}
	user, err := s.store.CreateUser(store.NewUser{Name: input.Name, Password: input.Password}, true)
	if err != nil {
		return nil, err
	}
	return user, s.startSession(r.w, r.Request, user, store.Origin{})
}

func (s *Server) login(r *request) (any, error) {
	if !s.logins.allow(clientAddress(r.Request), loginAttempts) {
		return nil, errTooMany
	}
	if !s.store.Settings().OIDC.PasswordLogin {
		return nil, fail(http.StatusForbidden, "error.password_login_off")
	}
	input, err := decode[credentials](r)
	if err != nil {
		return nil, err
	}
	user, err := s.store.Login(input.Name, input.Password)
	if err != nil {
		return nil, err
	}
	return user, s.startSession(r.w, r.Request, user, store.Origin{})
}

// signedOut names the address where signing out at the provider continues.
type signedOut struct {
	Redirect string `json:"redirect"`
}

func (s *Server) logout(r *request) (any, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, nil
	}
	http.SetCookie(r.w, s.cookie(r.Request, sessionCookie, "", -1))
	origin, err := s.store.EndSession(cookie.Value)
	if err != nil {
		return nil, err
	}
	if target := s.providerLogout(r.Request, origin); target != "" {
		return signedOut{target}, nil
	}
	return nil, nil
}

func (s *Server) getAccount(r *request) (any, error) { return s.store.User(r.user.ID) }

func (s *Server) changePassword(r *request) (any, error) {
	input, err := decode[passwordChange](r)
	if err != nil {
		return nil, err
	}
	if !s.logins.allow(clientAddress(r.Request), loginAttempts) {
		return nil, errTooMany
	}
	var origin store.Origin
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if origin, err = s.store.SessionOrigin(cookie.Value); err != nil {
			return nil, err
		}
	}
	if err := s.store.ChangePassword(r.user.ID, input.Old, input.Password); err != nil {
		return nil, err
	}
	// All sessions have ended; this one goes on with a new one
	return nil, s.startSession(r.w, r.Request, r.user, origin)
}

func (s *Server) unlinkSSO(r *request) (any, error) { return nil, s.store.UnlinkOIDC(r.user.ID) }

func (s *Server) getKeys(r *request) (any, error) { return s.store.APIKeys(r.user.ID) }

func (s *Server) createKey(r *request) (any, error) {
	input, err := decode[newKey](r)
	if err != nil {
		return nil, err
	}
	if input.Manage && !r.user.Admin() { // otherwise it would be ready in case the account is promoted later
		return nil, errForbidden
	}
	key, err := s.store.CreateAPIKey(r.user.ID, input.Name, input.Manage)
	return map[string]string{"key": key}, err
}

func (s *Server) deleteKey(r *request) (any, error) {
	id, err := r.id()
	if err != nil {
		return nil, err
	}
	return nil, s.store.DeleteAPIKey(r.user.ID, id)
}

// ───────────── Administration ─────────────

func (s *Server) getUsers(*request) (any, error) { return s.store.Users() }

func (s *Server) createUser(r *request) (any, error) {
	input, err := decode[store.NewUser](r)
	if err != nil {
		return nil, err
	}
	return s.store.CreateUser(input, false)
}

func (s *Server) updateUser(r *request) (any, error) {
	id, err := r.id()
	if err != nil {
		return nil, err
	}
	input, err := decode[userInput](r)
	if err != nil {
		return nil, err
	}
	if err := s.store.UpdateUser(id, input.Role, input.Disabled); err != nil {
		return nil, err
	}
	return s.store.User(id)
}

func (s *Server) setPassword(r *request) (any, error) {
	id, err := r.id()
	if err != nil {
		return nil, err
	}
	input, err := decode[passwordChange](r)
	if err != nil {
		return nil, err
	}
	return nil, s.store.SetPassword(id, input.Password)
}

func (s *Server) deleteUser(r *request) (any, error) {
	id, err := r.id()
	if err != nil {
		return nil, err
	}
	return nil, s.store.DeleteUser(id)
}
