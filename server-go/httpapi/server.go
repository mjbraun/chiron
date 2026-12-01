// Package httpapi is the transport. Chiron is a container of subjects; each has
// its own corpus and its own learner state.
//
// One transport-agnostic exchange endpoint per interaction: the app reads fully
// detached, and at a chapter boundary POSTs everything that happened (beat
// responses, check answers, confidence ratings, timings, override and catch-up
// requests) and receives grades, the gate result, the next chapter and updated
// state - over Wi-Fi directly, or pushed through iproxy on the USB path.
package httpapi

import (
	"encoding/json"
	"fmt"
	"github.com/mjbraun/personal-apps/sprite/claudecli"
	"log"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mjbraun/chiron/server/agent"
	"github.com/mjbraun/chiron/server/corpus"
	"github.com/mjbraun/chiron/server/llm"
	"github.com/mjbraun/chiron/server/pages"
	"github.com/mjbraun/chiron/server/primer"
	"github.com/mjbraun/chiron/server/state"
	"github.com/mjbraun/chiron/server/writing"
	"github.com/mjbraun/personal-apps/sprite/auth"
	"github.com/mjbraun/personal-apps/sprite/devagent"
	"github.com/mjbraun/personal-apps/sprite/devreq"
)

type SubjectSpec struct {
	ID        string `yaml:"id"`
	Title     string `yaml:"title"`
	CorpusDir string `yaml:"corpus_dir"`
	StateDir  string `yaml:"state_dir"`
}

type SessionConfig struct {
	MasteryGate          float64 `yaml:"mastery_gate"`
	ExtensionTrigger     float64 `yaml:"extension_trigger"`
	CheckItems           int     `yaml:"check_items"`
	CallbackFraction     float64 `yaml:"callback_fraction"`
	ChunkMinutes         float64 `yaml:"chunk_minutes"`
	BreakMinutes         float64 `yaml:"break_minutes"`
	LongBreakEveryChunks float64 `yaml:"long_break_every_chunks"`
}

type Config struct {
	Subjects  []SubjectSpec `yaml:"subjects"`
	StaticDir string        `yaml:"static_dir"`
	// KatexDir points at the KaTeX assets used when rendering chapters to
	// page images for e-ink clients (the same files the iPad bundles).
	KatexDir string `yaml:"katex_dir"`
	// FontsDir holds the bundled page faces (Source Serif 4, Source Sans 3)
	// referenced by the page stylesheet.
	FontsDir string `yaml:"fonts_dir"`
	// VisionModel transcribes handwritten ink submissions (loaded on demand
	// by the same OpenAI-compatible server as the text upstream).
	VisionModel string        `yaml:"vision_model"`
	Session     SessionConfig `yaml:"session"`
	AuthToken   string        `yaml:"auth_token"`
	// AuthDir holds the devices let in with tokens of their own; empty
	// means <parent>/state/auth. The gate and the MCP server read it too.
	AuthDir string `yaml:"auth_dir"`
	// PrimersDir holds captured primers; empty means <parent>/state/primers.
	PrimersDir string `yaml:"primers_dir"`
	// ReadingsDir holds books the reader imported to read as they are;
	// empty means <parent>/state/readings.
	ReadingsDir string `yaml:"readings_dir"`
	// RequestsDir holds change requests from the app for the agent;
	// empty means <parent>/state/requests.
	RequestsDir string `yaml:"requests_dir"`
	// BuildsDir holds app builds the build Mac made, a directory per
	// project, under it one per build named by its token and `latest` a
	// link to the current one; empty means <parent>/builds.
	BuildsDir string `yaml:"builds_dir"`
	// Projects are the apps whose change requests this server takes and
	// whose builds it offers (SPRITE-DEV-PLAN.md phase H); the agent
	// reads the same entries. A request or build route names one.
	Projects map[string]devagent.Project `yaml:"projects"`
	// Grade all free-text items of a check in one model call. Off by default:
	// the per-item path is the one verified end to end, and a check is the
	// moment a learner is most exposed to a regression.
	BatchGrading bool `yaml:"batch_grading"`

	Provider       string         `yaml:"provider"`
	AnthropicModel string         `yaml:"anthropic_model"`
	ClaudeCLIModel string         `yaml:"claude_cli_model"`
	Upstreams      []llm.Upstream `yaml:"upstreams"`
	LLM            llm.Config     `yaml:"llm"`
}

func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// Subject pairs a corpus with the learner state for it.
type Subject struct {
	ID    string
	Title string
	// Kind is "" for a book and KindPrimer for a captured primer, which has
	// no check and grows from margin notes.
	Kind   string
	Primer *primer.Meta
	// Built marks a book discovered beside the server, written here from
	// a brief: the learner's to take off the shelf, where a configured
	// book is not.
	Built    bool
	Corpus   *corpus.Corpus
	Learner  *state.Learner
	StateDir string
	Pages    *pages.Renderer

	// Background authoring state: one build at a time per subject, with the
	// failure kept for the pages meta to surface.
	buildMu    sync.Mutex
	building   bool
	buildErr   string
	buildStage string
	buildStart time.Time
}

func (sub *Subject) beginBuild() bool {
	sub.buildMu.Lock()
	defer sub.buildMu.Unlock()
	if sub.building {
		return false
	}
	sub.building = true
	sub.buildErr = ""
	sub.buildStage = "planning"
	sub.buildStart = time.Now()
	return true
}

// setStage names where the running build is: planning, writing, pages.
func (sub *Subject) setStage(stage string) {
	sub.buildMu.Lock()
	sub.buildStage = stage
	sub.buildMu.Unlock()
}

// buildProgress is the running build's stage and age in seconds, for the
// status the reader polls while waiting.
func (sub *Subject) buildProgress() (string, int) {
	sub.buildMu.Lock()
	defer sub.buildMu.Unlock()
	if !sub.building {
		return "", 0
	}
	return sub.buildStage, int(time.Since(sub.buildStart).Seconds())
}

func (sub *Subject) endBuild(err string) {
	sub.buildMu.Lock()
	sub.building = false
	sub.buildErr = err
	sub.buildMu.Unlock()
}

func (sub *Subject) buildStatus() (bool, string) {
	sub.buildMu.Lock()
	defer sub.buildMu.Unlock()
	return sub.building, sub.buildErr
}

type Server struct {
	cfg  *Config
	root string // directory config.yaml lives in
	// buildsDir is where app builds are offered from (Config.BuildsDir resolved).
	buildsDir string
	// requestsDir holds the change-request queues the apps fill and the
	// agent drains, one per project under it; requests are the queues
	// opened so far.
	requestsDir string
	requestsMu  sync.Mutex
	requests    map[string]*devreq.Store
	// transcribe overrides the ink vision transcriber; tests inject one.
	transcribe func(hint string, png []byte) (string, error)
	chain      llm.Chain
	token      string
	// devices are the devices let in beside the root key (token); nil on
	// a server run open.
	devices *auth.Store
	// authorizedKeys is sshd's file on the sprite; empty means device keys
	// cannot be enrolled here.
	authorizedKeys string
	// hub is the sprite agent's line to the app.
	hub *agent.Hub
	// primers are the captured documents by id, including those still
	// authoring or failed, which are not subjects.
	primersMu sync.Mutex
	primers   map[string]*primer.Meta
	rng       *rand.Rand
	rngMu     sync.Mutex

	mu       sync.RWMutex
	subjects map[string]*Subject

	// One check of the blogs at a time: every device asks for one when
	// the reader opens it, and they would otherwise take the same post
	// twice.
	feedMu sync.Mutex
	// One writer of the alerts file at a time.
	alertMu sync.Mutex

	// The book the reader last had open, so the client can reopen on it.
	// Persisted beside the subject state dirs: the client has no writable
	// storage and the server suspends between sessions.
	activeMu   sync.Mutex
	active     string
	activePath string
	shelves    *shelves
	// When each subject was last opened, for ordering the shelf by recency.
	opened *opened

	jobsMu sync.Mutex
	jobs   map[string]*Job
	// startGenerate begins a book's generation for a job already listed;
	// tests replace it with a recorder.
	startGenerate func(slug, title, brief string, named []string, planOnly bool)

	// renders tracks eager background page renders so tests (and shutdown)
	// can wait for them instead of racing temp-dir cleanup.
	renders sync.WaitGroup

	// Awake holds the sprite awake while a book is generated or a primer
	// authored; nil holds nothing. The sprite pauses when no one is
	// connected, and a job that runs for hours has no one connected for
	// most of them. RenewEvery is how often the hold is renewed (five
	// minutes when zero).
	Awake      devagent.Keeper
	RenewEvery time.Duration

	// The writer's pieces, made on first use; passes tracks the passes
	// running over them, so tests (and shutdown) can wait for them.
	piecesOnce sync.Once
	pieces     *writing.Store
	passes     sync.WaitGroup

	// researcher answers the stylist's questions; nil on a server whose
	// model cannot search the web. turns tracks the questions being
	// researched, so tests (and shutdown) can wait for them, turnsRunning
	// which they are, and researchMu lets one through at a time.
	researcher   Researcher
	turns        sync.WaitGroup
	turnsMu      sync.Mutex
	turnsRunning map[string]bool
	researchMu   sync.Mutex
}

func New(cfg *Config, root string) (*Server, error) {
	// CHIRON_AUTH_TOKEN is preferred over the config key so the secret lives in
	// the service environment rather than in a file on disk.
	token := strings.TrimSpace(os.Getenv("CHIRON_AUTH_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(cfg.AuthToken)
	}
	s := &Server{
		cfg:            cfg,
		root:           root,
		buildsDir:      buildsRoot(cfg, root),
		requestsDir:    requestsRoot(cfg, root),
		requests:       map[string]*devreq.Store{},
		token:          token,
		devices:        devicesStore(cfg, root, token),
		authorizedKeys: strings.TrimSpace(os.Getenv("CHIRON_AUTHORIZED_KEYS")),
		hub:            agent.NewHub(),
		rng:            rand.New(rand.NewSource(time.Now().UnixNano())),
		subjects:       map[string]*Subject{},
		jobs:           map[string]*Job{},

		primers: map[string]*primer.Meta{},
		chain: llm.New(llm.FactoryConfig{
			Provider: cfg.Provider, AnthropicModel: cfg.AnthropicModel,
			ClaudeCLIModel: cfg.ClaudeCLIModel, Upstreams: cfg.Upstreams, LLM: cfg.LLM,
			CLIConfigDir: filepath.Join(root, "claude"),
		}),
	}
	s.turnsRunning = map[string]bool{}
	if cli, ok := s.chain.(*llm.ClaudeCLI); ok {
		s.researcher = &claudecli.Researcher{Model: cli.Model, Latest: cli.Latest, ConfigDir: cli.ConfigDir}
	}
	s.startGenerate = func(slug, title, brief string, named []string, planOnly bool) {
		go s.generate(slug, title, brief, named, planOnly)
	}
	for _, spec := range cfg.Subjects {
		if err := s.register(spec.ID, spec.Title,
			resolve(root, spec.CorpusDir), resolve(root, spec.StateDir)); err != nil {
			return nil, fmt.Errorf("subject %s: %w", spec.ID, err)
		}
	}
	s.Discover()
	s.loadPrimers()
	s.loadReadings()
	if len(cfg.Subjects) > 0 {
		dir := filepath.Dir(resolve(root, cfg.Subjects[0].StateDir))
		s.activePath = filepath.Join(dir, "active-subject")
		if raw, err := os.ReadFile(s.activePath); err == nil {
			if id := strings.TrimSpace(string(raw)); id != "" {
				if _, ok := s.subject(id); ok {
					s.active = id
				}
			}
		}
	}
	s.shelves = loadShelves(shelvesPath(s.activePath))
	s.opened = loadOpened(s.activePath)
	return s, nil
}

// markActive records id as the open book. Best-effort persistence: a failed
// write only costs the reopen-on-last-book nicety after a restart.
func (s *Server) markActive(id string) {
	s.opened.mark(id)
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active == id {
		return
	}
	s.active = id
	if s.activePath != "" {
		if err := os.WriteFile(s.activePath, []byte(id+"\n"), 0o644); err != nil {
			log.Printf("active-subject: %v", err)
		}
	}
}

// dropActive forgets id as the open book when it was: a book taken off
// the shelf must not stay the one the shelf says is open.
func (s *Server) dropActive(id string) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active != id {
		return
	}
	s.active = ""
	if s.activePath != "" {
		if err := os.WriteFile(s.activePath, []byte("\n"), 0o644); err != nil {
			log.Printf("active-subject: %v", err)
		}
	}
}

func (s *Server) activeSubject() string {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	return s.active
}

// resolve interprets a config path relative to the config file, leaving an
// absolute path alone. filepath.Join would otherwise glue the two together,
// which pathlib in the Python implementation does not do.
func resolve(root, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

func (s *Server) register(id, title, corpusDir, stateDir string) error {
	c, err := corpus.Load(corpusDir)
	if err != nil {
		return err
	}
	l, err := state.Open(stateDir, c)
	if err != nil {
		return err
	}
	fonts := ""
	if s.cfg.FontsDir != "" {
		fonts = resolve(s.root, s.cfg.FontsDir)
	}
	s.mu.Lock()
	s.subjects[id] = &Subject{ID: id, Title: title, Corpus: c, Learner: l,
		StateDir: stateDir,
		Pages: &pages.Renderer{
			Off:      renderOff(),
			KatexDir: resolve(s.root, s.cfg.KatexDir),
			FontsDir: fonts,
			CacheDir: filepath.Join(stateDir, "pages"),
		}}
	s.mu.Unlock()
	return nil
}

// Discover registers every corpus-<slug>/ sibling directory not already
// configured.
//
// A subject the learner asked for through Teach-me has to survive a restart,
// and the alternative - rewriting config.yaml - would strip the comments that
// explain the flight settings. The corpus directory on disk is the record.
//
// Only fully-authored corpora register. A syllabus exists from the moment
// planning finishes, so a half-generated subject would otherwise appear in the
// library as a book whose chapters are missing.
func (s *Server) Discover() []string {
	parent := filepath.Dir(s.root)
	entries, err := filepath.Glob(filepath.Join(parent, "corpus-*"))
	if err != nil {
		return nil
	}
	sort.Strings(entries)

	s.mu.RLock()
	configured := map[string]bool{}
	for _, sub := range s.subjects {
		if abs, err := filepath.Abs(sub.Corpus.Dir); err == nil {
			configured[abs] = true
		}
	}
	s.mu.RUnlock()

	var found []string
	for _, dir := range entries {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "syllabus.yaml")); err != nil {
			continue
		}
		abs, err := filepath.Abs(dir)
		if err != nil || configured[abs] {
			continue
		}
		c, err := corpus.Load(dir)
		if err != nil {
			continue // a malformed corpus must not stop boot
		}
		if len(c.Units) < len(c.Syllabus.Units) {
			continue
		}
		id := strings.TrimPrefix(filepath.Base(dir), "corpus-")
		title := c.Syllabus.Title
		if title == "" {
			title = strings.Title(strings.ReplaceAll(id, "-", " ")) //nolint:staticcheck
		}
		if err := s.register(id, title, dir, filepath.Join(parent, "state", id)); err != nil {
			continue
		}
		s.mu.Lock()
		s.subjects[id].Built = true
		s.mu.Unlock()
		found = append(found, id)
	}
	return found
}

func (s *Server) subject(id string) (*Subject, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sub, ok := s.subjects[id]
	return sub, ok
}

// handleSubjectDelete takes a book built here off the shelf for good: its
// chapters, its learner record and its marks go with it, and it stays gone
// after a restart because the corpus directory on disk was the record. A
// configured book is not the learner's to remove, and a primer or a
// reading has its own route; each says so.
func (s *Server) handleSubjectDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("subject")
	sub, ok := s.subject(id)
	if !ok {
		writeError(w, http.StatusNotFound, "no subject %q", id)
		return
	}
	if sub.Kind != "" {
		writeError(w, http.StatusConflict, "%q is a %s; it goes through its own route", id, sub.Kind)
		return
	}
	if !sub.Built {
		writeError(w, http.StatusConflict, "%q is part of the server's configuration, not a book built here", id)
		return
	}
	s.mu.Lock()
	delete(s.subjects, id)
	s.mu.Unlock()
	s.dropActive(id)
	for _, dir := range []string{sub.Corpus.Dir, sub.StateDir} {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("delete %s: %v", id, err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"subject": id, "deleted": true})
}

func (s *Server) allSubjects() []*Subject {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Subject, 0, len(s.subjects))
	for _, sub := range s.subjects {
		out = append(out, sub)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ---------- transport ----------

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", s.handlePing)
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /subjects", s.handleSubjects)
	mux.HandleFunc("PUT /subjects/{subject}/shelf", s.handleSubjectShelf)
	mux.HandleFunc("GET /annotations/{subject}/{unit}", s.handleAnnotationsGet)
	mux.HandleFunc("PUT /annotations/{subject}/{unit}", s.handleAnnotationsPut)
	mux.HandleFunc("POST /annotations/{subject}/{unit}/reconcile", s.handleAnnotationsReconcile)
	mux.HandleFunc("POST /documents", s.handleDocumentUpload)
	mux.HandleFunc("POST /readings", s.handleReadingImport)
	mux.HandleFunc("POST /readings/page", s.handleReadingPage)
	mux.HandleFunc("POST /feeds", s.handleFeedFollow)
	mux.HandleFunc("GET /feeds", s.handleFeedList)
	mux.HandleFunc("POST /feeds/refresh", s.handleFeedRefresh)
	mux.HandleFunc("POST /readings/{id}/read", s.handleReadingRead)
	mux.HandleFunc("DELETE /readings/{id}", s.handleReadingDelete)
	mux.HandleFunc("PUT /readings/{id}/file", s.handleReadingReplace)
	mux.HandleFunc("POST /readings/{id}/refetch", s.handleReadingRefetch)
	mux.HandleFunc("GET /readings/{id}/assets", s.handleReadingAssetList)
	mux.HandleFunc("GET /readings/{id}/assets/{name}", s.handleReadingAsset)
	mux.HandleFunc("POST /dev/{project}/requests", s.handleRequestCreate)
	mux.HandleFunc("GET /dev/{project}/requests", s.handleRequestList)
	mux.HandleFunc("GET /dev/{project}/requests/{id}", s.handleRequestGet)
	mux.HandleFunc("POST /dev/{project}/requests/{id}/answer", s.handleRequestAnswer)
	mux.HandleFunc("POST /apps/{project}/stylist/turns", s.handleStylistAsk)
	mux.HandleFunc("GET /apps/{project}/stylist/turns/{id}", s.handleStylistAnswer)
	mux.HandleFunc("POST /alerts", s.handleAlertPost)
	mux.HandleFunc("GET /alerts", s.handleAlertList)
	mux.HandleFunc("GET /builds/{project}/latest", s.handleBuildLatest)
	mux.HandleFunc("GET /builds/{project}/{token}/install", s.handleBuildInstallPage)
	mux.HandleFunc("GET /builds/{project}/{token}/{file}", s.handleBuildFile)
	mux.HandleFunc("GET /documents/{doc}", s.handleDocumentGet)
	mux.HandleFunc("GET /documents/{doc}/file", s.handleDocumentFile)
	mux.HandleFunc("PUT /documents/{doc}/position", s.handleDocumentPosition)
	mux.HandleFunc("PUT /documents/{doc}/file", s.handleDocumentReplace)
	mux.HandleFunc("GET /subjects/{subject}/units/{unit}/text", s.handleUnitTextGet)
	mux.HandleFunc("PUT /subjects/{subject}/units/{unit}/text", s.handleUnitTextPut)
	mux.HandleFunc("DELETE /documents/{doc}", s.handleDocumentDelete)
	mux.HandleFunc("GET /documents/{doc}/ink", s.handleDocumentInkAll)
	mux.HandleFunc("PUT /documents/{doc}/ink/{page}", s.handleDocumentInkPut)
	mux.HandleFunc("POST /pieces", s.handlePieceCreate)
	mux.HandleFunc("GET /pieces/{id}", s.handlePieceGet)
	mux.HandleFunc("PUT /pieces/{id}", s.handlePiecePut)
	mux.HandleFunc("DELETE /pieces/{id}", s.handlePieceDelete)
	mux.HandleFunc("GET /pieces/{id}/revisions", s.handlePieceRevisions)
	mux.HandleFunc("POST /pieces/{id}/revisions", s.handlePieceMark)
	mux.HandleFunc("GET /pieces/{id}/revisions/{n}", s.handlePieceRevision)
	mux.HandleFunc("POST /pieces/{id}/runs", s.handlePassStart)
	mux.HandleFunc("GET /pieces/{id}/runs/{run}", s.handlePassGet)
	mux.HandleFunc("DELETE /pieces/{id}/runs/{run}", s.handlePassDelete)
	mux.HandleFunc("PUT /pieces/{id}/runs/{run}/findings/{finding}", s.handleFindingPut)
	mux.HandleFunc("POST /pieces/{id}/runs/{run}/findings/{finding}/replies", s.handleFindingReply)
	mux.HandleFunc("GET /pieces/{id}/notes", s.handleNotes)
	mux.HandleFunc("POST /pieces/{id}/notes", s.handleNoteAdd)
	mux.HandleFunc("GET /pieces/{id}/notes/{note}", s.handleNoteGet)
	mux.HandleFunc("DELETE /pieces/{id}/notes/{note}", s.handleNoteDelete)
	mux.HandleFunc("POST /pieces/{id}/reviews", s.handleReview)
	mux.HandleFunc("POST /pieces/{id}/research/queries", s.handleResearchQueries)
	mux.HandleFunc("POST /writing/compare", s.handleCompare)
	mux.HandleFunc("GET /writing/settings", s.handleWritingSettingsGet)
	mux.HandleFunc("PUT /writing/settings", s.handleWritingSettingsPut)
	mux.HandleFunc("GET /shelves", s.handleShelves)
	mux.HandleFunc("POST /shelves", s.handleShelfCreate)
	mux.HandleFunc("PUT /shelves/{shelf}", s.handleShelfRename)
	mux.HandleFunc("DELETE /shelves/{shelf}", s.handleShelfDelete)
	mux.HandleFunc("GET /state", s.handleState)
	mux.HandleFunc("GET /review-schedule", s.handleReviewSchedule)
	mux.HandleFunc("GET /chapter/{subject}", s.handleChapter)
	mux.HandleFunc("GET /pages/{subject}", s.handlePagesMeta)
	mux.HandleFunc("GET /pages/{subject}/{page}", s.handlePage)
	mux.HandleFunc("GET /pages/{subject}/results", s.handleResultsMeta)
	mux.HandleFunc("GET /pages/{subject}/results/{page}", s.handleResultsPage)
	mux.HandleFunc("GET /pages/{subject}/contents", s.handleContentsMeta)
	mux.HandleFunc("GET /pages/{subject}/contents/{page}", s.handleContentsPage)
	mux.HandleFunc("POST /ink/{subject}", s.handleInk)
	mux.HandleFunc("POST /ask/{subject}", s.handleAsk)
	mux.HandleFunc("GET /generated/{subject}/{ref}", s.handleGenerated)
	mux.HandleFunc("POST /flag/{subject}", s.handleFlag)
	mux.HandleFunc("GET /flags/{subject}", s.handleFlagList)
	mux.HandleFunc("POST /primer/capture", s.handlePrimerCapture)
	mux.HandleFunc("GET /primer/{subject}/plan", s.handlePrimerPlan)
	mux.HandleFunc("POST /primer/{subject}/plan", s.handlePrimerPlanTurn)
	mux.HandleFunc("POST /primer/{subject}/build", s.handlePrimerBuild)
	mux.HandleFunc("POST /primer/{subject}/discard", s.handlePrimerDiscard)
	mux.HandleFunc("DELETE /primer/{subject}", s.handlePrimerDelete)
	mux.HandleFunc("DELETE /subjects/{subject}", s.handleSubjectDelete)
	mux.HandleFunc("POST /primer/{subject}/extend", s.handlePrimerExtend)
	mux.HandleFunc("POST /auth/enrol", s.handleDeviceEnrol)
	mux.HandleFunc("POST /auth/devices", s.handleDeviceIssue)
	mux.HandleFunc("GET /auth/devices", s.handleDeviceList)
	mux.HandleFunc("DELETE /auth/devices/{id}", s.handleDeviceRevoke)
	mux.HandleFunc("POST /auth/invites", s.handleInvite)
	mux.HandleFunc("GET /auth/me", s.handleMe)
	mux.HandleFunc("DELETE /auth/me", s.handleMeDelete)
	mux.HandleFunc("POST /agent/pubkey", s.handleEnrolKey)
	mux.HandleFunc("GET /agent/keys", s.handleListKeys)
	mux.HandleFunc("POST /agent/keys/revoke", s.handleRevokeKey)
	mux.HandleFunc("GET /agent/app", s.handleAgentApp)
	mux.HandleFunc("POST /agent/cmd", s.handleAgentCmd)
	mux.HandleFunc("GET /agent/status", s.handleAgentStatus)
	mux.HandleFunc("POST /drive/cmd", s.handleDriveCmd)
	mux.HandleFunc("GET /drive/next", s.handleDriveNext)
	mux.HandleFunc("POST /drive/ack", s.handleDriveAck)
	mux.HandleFunc("GET /drive/ack", s.handleDriveAck)
	mux.HandleFunc("POST /exchange", s.handleExchange)
	mux.HandleFunc("POST /reset", s.handleReset)
	mux.HandleFunc("POST /teach/turn", s.handleTeachTurn)
	mux.HandleFunc("POST /teach/create", s.handleTeachCreate)
	mux.HandleFunc("GET /teach/jobs", s.handleTeachJobs)
	return s.requireToken(mux)
}

// requireToken guards everything auth.Open does not name: the root key
// opens all of it, a device's token what its scopes reach.
//
// An empty token leaves the server open, which is correct on the flight LAN
// where the only client is the iPad on a Mac-hosted network. It is not optional
// on a public URL: without it, anyone who finds the endpoint spends the tutor's
// model budget.
func (s *Server) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			next.ServeHTTP(w, r)
			return
		}
		who, code := auth.Guard{Key: s.token, Store: s.devices}.Check(r)
		switch code {
		case http.StatusUnauthorized:
			writeJSON(w, code, map[string]string{"detail": "unauthorized"})
		case http.StatusForbidden:
			writeJSON(w, code, map[string]string{"detail": "this device is not let in here"})
		default:
			next.ServeHTTP(w, auth.WithPrincipal(r, who))
		}
	})
}

// renderOff reads CHIRON_RENDER: "0", "off" or "false" switch page images
// off for the whole server.
func renderOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CHIRON_RENDER"))) {
	case "0", "off", "false":
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, format string, a ...any) {
	// The response is the error's only copy unless we log it too: a client
	// that gave up (or an edge proxy that cut the connection) makes the
	// failure invisible.
	detail := fmt.Sprintf(format, a...)
	log.Printf("http %d: %s", status, detail)
	writeJSON(w, status, map[string]string{"detail": detail})
}

// handlePing is an unauthenticated liveness probe that deliberately reveals
// nothing.
func (s *Server) handlePing(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	subjects := map[string][]string{}
	for _, sub := range s.allSubjects() {
		var units []string
		for _, uid := range sub.Corpus.UnitOrder() {
			if _, ok := sub.Corpus.Units[uid]; ok {
				units = append(units, uid)
			}
		}
		subjects[sub.ID] = units
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "llm": s.chain.Status(), "subjects": subjects,
	})
}

func (s *Server) handleSubjects(w http.ResponseWriter, _ *http.Request) {
	type row struct {
		ID           string  `json:"id"`
		Title        string  `json:"title"`
		Kind         string  `json:"kind"`
		Unread       int     `json:"unread,omitempty"`
		UnitsTotal   int     `json:"units_total"`
		UnitsCleared int     `json:"units_cleared"`
		CurrentUnit  *string `json:"current_unit"`
		Debt         int     `json:"debt"`
		// Primers only: how the capture is doing and where it came from.
		Status     string         `json:"status,omitempty"`
		Error      string         `json:"error,omitempty"`
		Source     *primer.Source `json:"source,omitempty"`
		CapturedAt string         `json:"captured_at,omitempty"`
		// Drafts only: what the capture is to become, the book it is
		// becoming, and how far that is.
		Scale    string `json:"scale,omitempty"`
		Book     string `json:"book,omitempty"`
		Progress string `json:"progress,omitempty"`
		// Documents only: pages in the PDF and the page last read.
		Pages int `json:"pages,omitempty"`
		Page  int `json:"page,omitempty"`
		// Documents and readings: which copy of the text this is, so a
		// device knows when a revised copy replaced the one it holds, and
		// the copies replaced. A page carries the address it came from.
		Version  int       `json:"version,omitempty"`
		Versions []Version `json:"versions,omitempty"`
		URL      string    `json:"url,omitempty"`
		// Built says a book was written here and may be taken off the shelf.
		Built bool `json:"built,omitempty"`
		// The shelf it is on, if any.
		Shelf string `json:"shelf,omitempty"`
		// When it last changed or was last opened, for ordering by recency.
		UpdatedAt string `json:"updated_at,omitempty"`
	}
	out := []row{}
	for _, sub := range s.allSubjects() {
		r := row{
			ID: sub.ID, Title: sub.Title, Kind: "book", Built: sub.Built,
			UnitsTotal:   len(sub.Corpus.UnitOrder()),
			UnitsCleared: len(sub.Learner.ClearedUnits()),
			CurrentUnit:  sub.Learner.Snapshot().CurrentUnit,
			Debt:         len(sub.Learner.OpenDebt()),
			Shelf:        s.shelves.shelfOf(sub.ID),
			UpdatedAt:    s.subjectUpdated(sub),
		}
		if sub.Kind == KindReading || sub.Kind == KindFeed {
			r.Kind = sub.Kind
			if m, err := readReadingMeta(s.readingsRoot(), sub.ID); err == nil {
				r.Version, r.Versions, r.URL = m.Version, m.Versions, m.URL
			}
		} else {
			tv := readTextVersions(sub)
			r.Version, r.Versions = tv.Version, tv.Versions
		}
		if sub.Kind == KindFeed {
			r.Unread = s.unreadFor(s.readingsRoot(), sub.ID)
		}
		if sub.Kind == KindPrimer && sub.Primer != nil {
			r.Kind, r.Status = KindPrimer, sub.Primer.Status
			src := sub.Primer.Source
			src.Text = clipText(src.Text, 200)
			r.Source = &src
			r.CapturedAt = sub.Primer.CapturedAt.Format(time.RFC3339)
		}
		out = append(out, r)
	}
	for _, m := range s.pendingPrimers() {
		src := m.Source
		src.Text = clipText(src.Text, 200)
		out = append(out, row{
			ID: m.ID, Title: m.Title, Kind: KindPrimer, Status: m.Status, Error: m.Error,
			Source: &src, CapturedAt: m.CapturedAt.Format(time.RFC3339),
			Scale: m.Scale, Book: m.Book, Progress: s.progressOf(m),
			Shelf: s.shelves.shelfOf(m.ID), UpdatedAt: s.updatedAt(m.ID, m.CapturedAt),
		})
	}
	for _, d := range s.documents() {
		out = append(out, row{ID: d.ID, Title: d.Title, Kind: "pdf", Pages: d.Pages, Page: d.Page, Version: d.Version, Versions: d.Versions, Shelf: s.shelves.shelfOf(d.ID),
			UpdatedAt: s.updatedAt(d.ID, stamp(d.ImportedAt), mtime(s.documentPath(d.ID)))})
	}
	for _, p := range s.pieceRows() {
		out = append(out, row{ID: p.ID, Title: p.Title, Kind: KindPiece, Shelf: p.Shelf, UpdatedAt: p.UpdatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subjects": out,
		"shelves":  s.shelves.view(s.subjectExists),
		"active":   s.activeSubject(),
	})
}

func (s *Server) subjectParam(r *http.Request) string {
	if id := r.URL.Query().Get("subject"); id != "" {
		return id
	}
	return "ai"
}
