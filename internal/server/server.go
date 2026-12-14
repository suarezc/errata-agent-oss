package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/boxes"
	"errata-agent/internal/browser"
	"errata-agent/internal/channel/imessage"
	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
	"errata-agent/internal/embed"
	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/remote"
	"errata-agent/internal/runner"
	"errata-agent/internal/session"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

const (
	EnvPort  = "ERRATA_AGENT_PORT"
	EnvData  = "ERRATA_AGENT_DATA"
	EnvToken = "ERRATA_AGENT_TOKEN"
)

const DefaultPort = 3839

type Config struct {
	Host    string
	Port    int
	DataDir string
	Token   string
	// TokenFile is the file the token was read from when the server made it.
	TokenFile string
}

// DefaultToken is the token of a Context built with none, which tests do.
// A server started from the environment never has it.
const DefaultToken = "errata-dev"

const EnvHost = "ERRATA_AGENT_HOST"

// DefaultHost is loopback, so a server started with no settings is not
// reachable from the network with the default token.
const DefaultHost = "127.0.0.1"

func ConfigFromEnv() (Config, error) {
	cfg := Config{Host: DefaultHost, Port: DefaultPort}
	if host := strings.TrimSpace(os.Getenv(EnvHost)); host != "" {
		cfg.Host = host
	}
	if raw := strings.TrimSpace(os.Getenv(EnvPort)); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil {
			return Config{}, fmt.Errorf("%s=%q is not a port", EnvPort, raw)
		}
		cfg.Port = port
	}
	cfg.DataDir = strings.TrimSpace(os.Getenv(EnvData))
	if cfg.DataDir == "" {
		cfg.DataDir = "data"
	}
	absolute, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return Config{}, err
	}
	cfg.DataDir = absolute
	cfg.Token = strings.TrimSpace(os.Getenv(EnvToken))
	if cfg.Token == "" {
		if cfg.Token, err = generatedToken(cfg.DataDir); err != nil {
			return Config{}, err
		}
		cfg.TokenFile = filepath.Join(cfg.DataDir, TokenFile)
	}
	if len(cfg.Token) < MinToken {
		return Config{}, fmt.Errorf("%s is %d characters and the server needs at least %d: "+
			"generate one with openssl rand -hex 24, or unset it and the server makes one",
			EnvToken, len(cfg.Token), MinToken)
	}
	return cfg, nil
}

const (
	// TokenFile holds the token the server made because none was set.
	TokenFile = "token"
	// MinToken is the shortest token the server starts with.
	MinToken = 16
)

// generatedToken reads the token file in the data directory, and makes it
// with a random token the first time.
func generatedToken(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, TokenFile)
	if raw, err := os.ReadFile(path); err == nil {
		if token := strings.TrimSpace(string(raw)); len(token) >= MinToken {
			return token, os.Chmod(path, 0o600)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	return token, os.WriteFile(path, []byte(token+"\n"), 0o600)
}

type Context struct {
	Config Config
	Store  *store.Store
	Models *model.Registry
	Core   *core.Core

	Browser browser.Provider

	WhatsApp *whatsapp.Channel

	IMessage *imessage.Channel

	Clock *Clock

	Boxes *boxes.Pool

	Embed embed.Setup
}

func NewContext(cfg Config) (*Context, error) {
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if cfg.Token == "" {
		cfg.Token = DefaultToken
	}

	models := model.NewRegistry(keyvault{db})

	if err := models.CheckModels(); err != nil {
		db.Close()
		return nil, err
	}

	pages, err := browser.FromEnv()
	if err != nil {
		db.Close()
		return nil, err
	}
	loop := core.New(db, models, pages)

	clock, err := clockFromEnv()
	if err != nil {
		db.Close()
		return nil, err
	}
	if clock != nil {
		loop.Now = clock.Now
		loop.Runner.Now = clock.Now
		clock.pin(clock.Now)
	}

	// iMessage is reached first: with both on and nothing heard yet, a message goes
	// to the first, and WhatsApp refuses free text outside its 24-hour window.
	texts := imessage.FromEnv(db)
	loop.Reach(texts)

	channel := whatsapp.FromEnv(db)
	loop.Reach(channel)

	host, minting, err := boxes.ConfigFromEnv()
	if err != nil {
		db.Close()
		return nil, err
	}
	var pool *boxes.Pool
	if minting {
		pool = boxes.New(db, boxes.NewClient(host))
		loop.Runner.Boxes = pool
		loop.Runner.BoxHome = host.Home
	}

	schema.OfferBox(minting)

	vectors := embed.FromEnv(cfg.DataDir)
	if vectors.Sidecar != nil {
		vectors.Sidecar.Start()
	}
	db.AttachEmbedderLog(vectors.Embedder, os.Stderr)

	if err := loop.RecordSearch(); err != nil {
		db.Close()
		return nil, err
	}
	loop.Strand()
	if removed := browser.SweepCopies(cfg.DataDir); removed > 0 {
		_ = db.Append(runner.EventBrowserCopiesRemoved, store.EventIDs{},
			map[string]any{"copies": removed, "at": "start"})
	}
	return &Context{
		Config: cfg, Store: db, Models: models, Core: loop,
		Browser: pages, WhatsApp: channel, IMessage: texts, Clock: clock, Boxes: pool,
		Embed: vectors,
	}, nil
}

func (c *Context) Close() error {
	c.Core.Wait()

	if c.Core != nil && c.Core.Runner != nil {
		c.Core.Runner.CloseWarm(context.Background())
	}

	browser.ShutdownLocal()
	err := c.Store.Close()
	c.Embed.Stop()
	return err
}

type keyvault struct{ store *store.Store }

func (v keyvault) Load(provider string) (string, bool) {
	secret, found, err := v.store.ProviderKeySecret(provider)
	if err != nil {
		return "", false
	}
	return secret, found
}

func (v keyvault) Store(provider, label, secret string) error {
	_, err := v.store.SetProviderKey(provider, label, secret)
	return err
}

type Server struct {
	ctx      *Context
	mux      *http.ServeMux
	http     *http.Server
	listener net.Listener
}

func New(ctx *Context) *Server {
	s := &Server{ctx: ctx, mux: http.NewServeMux()}
	s.routes(s.mux)
	return s
}

func (s *Server) Context() *Context { return s.ctx }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.cors(w, r) {
		return
	}
	if s.fromBox(w, r) {
		return
	}
	if !isPublic(r) && !s.authorized(w, r) {
		return
	}
	s.mux.ServeHTTP(w, r)
}

func isPublic(r *http.Request) bool {
	path := r.URL.Path
	if r.Method == http.MethodGet && strings.HasPrefix(path, "/home/") {
		return true
	}

	if owner.Owns(path) &&
		(r.Method == http.MethodGet || r.Method == http.MethodPost) {
		return true
	}

	// Linq checks a media address with HEAD before it fetches it.
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		strings.HasPrefix(path, owner.SharePath) {
		return true
	}
	if strings.HasPrefix(path, vault.AskPath) &&
		(r.Method == http.MethodGet || r.Method == http.MethodPost) {
		return true
	}

	if r.Method == http.MethodGet && path == google.CallbackPath {
		return true
	}

	if r.Method == http.MethodGet && (path == remote.ClientPath || path == remote.CallbackPath) {
		return true
	}

	if r.Method == http.MethodPost && path == boxes.ReadyPath {
		return true
	}

	if r.Method == http.MethodGet && path == boxes.BridgePath {
		return true
	}
	return path == "/" || path == "/index.html" || path == "/graph.html" ||
		path == "/metrics.html" || path == "/vault.html" ||
		path == "/gate.html" || path == whatsapp.Path ||
		path == whatsapp.StatusPath || path == imessage.Path
}

func byQueryToken(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	path := r.URL.Path
	return strings.HasSuffix(path, "/latest-shot") ||
		(strings.HasPrefix(path, "/artifacts/") && strings.HasSuffix(path, "/file")) ||
		strings.HasPrefix(path, "/trips/") ||

		path == "/home"
}

// EnvCORSOrigin names the one other origin whose pages may call the API.
// Unset, no cross-origin page may: the server's own pages are same-origin.
const EnvCORSOrigin = "ERRATA_AGENT_CORS_ORIGIN"

func (s *Server) cors(w http.ResponseWriter, r *http.Request) bool {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	origin := strings.TrimSpace(os.Getenv(EnvCORSOrigin))
	if origin != "" {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Vary", "Origin")
	}
	if r.Method != http.MethodOptions {
		return false
	}
	if origin == "" {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	h.Set("Access-Control-Max-Age", "86400")
	h.Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (s *Server) authorized(w http.ResponseWriter, r *http.Request) bool {
	if s.tokenOK(r) {
		return true
	}
	if !tokenOnly(r) && cookieMayAuthorize(r) && session.Check(s.ctx.Store, r) {

		session.Renew(s.ctx.Store, w, r)
		return true
	}
	writeError(w, http.StatusUnauthorized, "unauthorized — send Authorization: Bearer <token>")
	return false
}

func (s *Server) tokenOK(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	token := ""
	if strings.HasPrefix(auth, "Bearer ") {
		token = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	if token == "" && byQueryToken(r) {

		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	return token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.ctx.Config.Token)) == 1
}

func (s *Server) Start() error {
	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%d", s.ctx.Config.Host, s.ctx.Config.Port))
	if err != nil {
		return err
	}
	s.listener = listener
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 1 << 16}
	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "errata-agent:", err)
		}
	}()
	return nil
}

func (s *Server) Port() int {
	if s.listener == nil {
		return s.ctx.Config.Port
	}
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *Server) Close(ctx context.Context) error {
	var err error
	if s.http != nil {
		err = s.http.Shutdown(ctx)
	}
	if closeErr := s.ctx.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (s *Server) Banner() string {
	cfg := s.ctx.Config
	selected := s.ctx.Models.Selected()
	settings := model.Current()
	lines := []string{fmt.Sprintf(
		"errata-agent listening on http://%s:%d · data %s · %s · %s",
		cfg.Host, s.Port(), cfg.DataDir, model.Label(selected), settings.Line())}
	if selected == model.ProviderMock {
		lines = append(lines, "  the scripted mock is answering — "+model.MissingSignInMessage)
	} else if !model.RunsTools(selected) {

		lines = append(lines, "  "+model.Label(selected)+
			" cannot run a worker step — it has no native function calling, so every step will fail")
	}

	if cfg.TokenFile != "" {
		lines = append(lines, "  token: "+EnvToken+" is unset, so the server made one — read it from "+cfg.TokenFile)
	}
	if from := s.ctx.Store.VaultKeyFrom(); from != "" {
		lines = append(lines, "  vault: saved secrets are encrypted with the key in "+from)
	}
	if line := s.ctx.Clock.Line(); line != "" {
		lines = append(lines, "  "+line)
	}
	if cfg.Host == "0.0.0.0" {
		for _, ip := range lanAddresses() {
			lines = append(lines, fmt.Sprintf("  reachable at http://%s:%d", ip, s.Port()))
		}
	}
	return strings.Join(lines, "\n")
}

func lanAddresses() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			out = append(out, n.IP.String())
		}
	}
	return out
}
