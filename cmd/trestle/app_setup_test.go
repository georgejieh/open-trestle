package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/reviewapp"
	"github.com/georgejieh/open-trestle/internal/secretscan"
	"github.com/georgejieh/open-trestle/internal/webui"
	"github.com/georgejieh/open-trestle/modelcatalog"
	"github.com/georgejieh/open-trestle/spending"
)

// The setup of the web UI against the real server, with the offline fakes the
// wizard's tests use. No test reaches a provider or a real credential store.

type setupClockAt struct{ at time.Time }

func (c setupClockAt) Now() time.Time { return c.at }

// setupClockHook runs hook, once set, whenever the time is read.
type setupClockHook struct {
	at   time.Time
	hook func()
}

func (c *setupClockHook) Now() time.Time {
	if c.hook != nil {
		c.hook()
	}
	return c.at
}

type setupBackend struct {
	terminalBackend
	clock setupClock
}

func (b setupBackend) OpenSetup(ctx context.Context) reviewapp.SetupSession {
	return openSetupSession(ctx, b.checkout, b.clock)
}

// setupPage is a page that talks to a served UI, and keeps everything the
// server ever answered.
type setupPage struct {
	t             *testing.T
	address       string
	token         string
	state         reviewapp.Setup
	open          bool
	heard         bytes.Buffer
	home          string
	checkout      string
	stopServer    context.CancelFunc
	serverStopped chan struct{}
}

func (p *setupPage) send(method, path string, body any, want int) string {
	p.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			p.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, p.address+path, reader)
	if err != nil {
		p.t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+p.token)
	request.Header.Set("Origin", p.address)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	p.heard.Write(answer)
	if response.StatusCode != want {
		p.t.Fatalf("%s %s: status %d, want %d: %s", method, path, response.StatusCode, want, answer)
	}
	return string(answer)
}

// do sends a request of the session and reads the state it leaves.
func (p *setupPage) do(action string, fields map[string]any) reviewapp.Setup {
	p.t.Helper()
	p.read(p.send(http.MethodPost, "/api/setup/"+action, p.form(fields), http.StatusOK))
	return p.state
}

// form is fields from the form the page shows.
func (p *setupPage) form(fields map[string]any) map[string]any {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["session"], fields["revision"] = p.state.Session, p.state.Revision
	return fields
}

func (p *setupPage) cancel() {
	p.t.Helper()
	p.read(p.send(http.MethodPost, "/api/setup/cancel", map[string]any{"session": p.state.Session}, http.StatusOK))
}

func (p *setupPage) read(answer string) {
	p.t.Helper()
	var body struct{ Setup *reviewapp.Setup }
	if err := json.Unmarshal([]byte(answer), &body); err != nil {
		p.t.Fatalf("%v: %s", err, answer)
	}
	p.open = body.Setup != nil
	p.state = reviewapp.Setup{}
	if p.open {
		p.state = *body.Setup
	}
}

func (p *setupPage) answer(step int, answers map[string]string) reviewapp.Setup {
	p.t.Helper()
	return p.do("answers", map[string]any{"step": step, "answers": answers})
}

// at fails the test unless the page is at the step, which nothing blocks.
func (p *setupPage) at(step int) {
	p.t.Helper()
	if p.state.Phase != "steps" || p.state.Step != step || p.state.Problem != nil {
		p.t.Fatalf("at step %d of %q, problem %+v, questions %+v", p.state.Step, p.state.Phase, p.state.Problem, p.state.Questions)
	}
}

func (p *setupPage) question(name string) reviewapp.SetupQuestion {
	index := slices.IndexFunc(p.state.Questions, func(q reviewapp.SetupQuestion) bool { return q.Name == name })
	if index < 0 {
		return reviewapp.SetupQuestion{}
	}
	return p.state.Questions[index]
}

func (p *setupPage) says(text string) bool {
	return strings.Contains(p.heard.String(), text)
}

func (p *setupPage) row(rows []reviewapp.Row, label string) reviewapp.Row {
	p.t.Helper()
	index := slices.IndexFunc(rows, func(row reviewapp.Row) bool { return strings.HasPrefix(row.Label, label) })
	if index < 0 {
		p.t.Fatalf("no row %q in %+v", label, rows)
	}
	return rows[index]
}

// setupPageFor serves the UI for checkout with a home folder of its own.
func setupPageFor(t *testing.T, checkout string, clock setupClock) *setupPage {
	t.Helper()
	keyStoreForTest(t)
	clearSessionKeys(t)
	spendingTestStore(t)
	remoteScannerInstalled(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if initEvidenceTransport == nil {
		initEvidenceTransport = initOfflineTransport{}
		t.Cleanup(func() { initEvidenceTransport = nil })
	}
	previous := initDetectLocalServers
	initDetectLocalServers = func(context.Context) []initLocalServer { return initFakeLocalServers }
	t.Cleanup(func() { initDetectLocalServers = previous })
	if checkout != "" {
		checkoutGit(t, checkout, "symbolic-ref", "HEAD", "refs/heads/review")
		var err error
		if checkout, err = filepath.EvalSymlinks(checkout); err != nil {
			t.Fatal(err)
		}
		t.Chdir(checkout)
	}
	page := &setupPage{t: t, home: home, checkout: checkout}
	page.serve(setupBackend{terminalBackend{checkout: checkout}, clock})
	return page
}

func (p *setupPage) serve(backend webui.Backend) {
	p.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	server, address, err := webui.Listen(ctx, backend, 0, webui.Files())
	if err != nil {
		p.t.Fatal(err)
	}
	p.address, p.token, _ = strings.Cut(address, "/#token=")
	p.stopServer, p.serverStopped = cancel, make(chan struct{})
	go func() {
		defer close(p.serverStopped)
		_ = server.Serve()
	}()
	p.t.Cleanup(func() {
		cancel()
		<-p.serverStopped
	})
}

func (p *setupPage) begin() {
	p.t.Helper()
	p.read(p.send(http.MethodPost, "/api/setup", nil, http.StatusOK))
}

// setupCommits answers the fixture's commits: it has no default branch.
func (p *setupPage) setupCommits(provider string) {
	p.t.Helper()
	if base := p.question("base"); !base.Missing || p.state.Step != 1 {
		p.t.Fatalf("no commits are asked for: %+v", p.state.Questions)
	}
	p.answer(1, map[string]string{"base": "base", "head": "review", "provider": provider})
	p.at(1)
}

func setupFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"routes.json", "policy.json", "bootstrap.json", "NEXT-STEPS.txt"} {
		files[name] = strings.ReplaceAll(stringMustRead(t, filepath.Join(dir, name)), dir, "FOLDER")
	}
	return files
}

// The page saves exactly what the wizard saves for the same answers.
func TestWebSetupSavesWhatTheWizardSaves(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", remoteTestKey)
	t.Setenv("USER", "fixture-user")
	fake := fakeOpenRouter(t, initOpenRouterModels()...)
	checkout := remoteBootstrapCheckout(t)
	clock := setupClockAt{time.Now().UTC().Truncate(time.Second)}
	page := setupPageFor(t, checkout, clock)

	state := os.Getenv("XDG_STATE_HOME")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	script := strings.NewReader("1\nvendor/generator\nother/verifier\n20\n\nn\n")
	if code := runInitWithClock(t.Context(), []string{"--base", "refs/heads/base", "--head", "refs/heads/review"}, script, &stdout, &stderr, clock); code != initExitDone {
		t.Fatalf("init exit=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	wizard := setupFiles(t, defaultSetupDirectory(page.checkout))
	t.Setenv("HOME", page.home)
	t.Setenv("XDG_STATE_HOME", state)
	requests := len(fake.requests)

	page.begin()
	if len(fake.requests) != requests {
		t.Fatal("setup sent a request before a provider was picked")
	}
	page.setupCommits("openrouter")
	if len(fake.requests) != requests || page.state.Destination != "Each review scans the selected source for secrets, then sends it to OpenRouter." || page.state.Key.Set != "from the environment" {
		t.Fatalf("step 1: %d requests, %+v", len(fake.requests), page.state)
	}
	page.answer(2, nil)
	page.at(2)
	if len(page.state.Finder) != 46 || page.state.Finder[0].ID != "vendor/generator" || page.state.Finder[0].Price != "up to $3.30 in / $16.50 out per million tokens" || !slices.Contains(page.state.Finder[0].Notes, "zero data retention") || page.state.Rule != initCheckerRule {
		t.Fatalf("models %d: %+v", len(page.state.Finder), page.state.Finder[:1])
	}
	page.answer(3, map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier"})
	page.at(3)
	if len(page.state.FinderFacts) == 0 || !strings.HasPrefix(page.state.FinderFacts[0], "zero data retention on 2 endpoints") || page.question("spending-limit").Value != "20" || page.state.Spending.Unset != "" {
		t.Fatalf("step 3: %+v %+v", page.state.FinderFacts, page.state.Spending)
	}
	page.answer(5, nil)
	page.at(5)
	if len(page.state.Declarations) != 1 || page.state.Declarations[0].Facts[0] != "each review scans the selected source for secrets, then sends it to OpenRouter for vendor/generator and other/verifier" || page.row(page.state.Summary, "Runs on").Value != "OpenRouter, zero data retention required on every request" {
		t.Fatalf("step 5: %+v %+v", page.state.Declarations, page.state.Summary)
	}
	initAssertAbsent(t, filepath.Join(page.home, ".local"))
	saved := page.do("save", nil).Saved
	if page.state.Phase != "saved" || !saved.Ready || page.row(saved.Rows, "Spending").Value != "Saved a $20.00 monthly limit for OPEN_TRESTLE_PROVIDER_OPENROUTER, alerts at 80% and 100%." {
		t.Fatalf("saved %+v", saved)
	}
	dir := defaultSetupDirectory(page.checkout)
	for name, content := range setupFiles(t, dir) {
		if content != wizard[name] {
			t.Errorf("%s differs from the wizard's:\n%s\nwant\n%s", name, content, wizard[name])
		}
	}
	initAssertProtected(t, dir, "routes.json", "policy.json", "bootstrap.json", "NEXT-STEPS.txt", "checks.json")
	if allowed, decided := readChecksConsent(dir, checksRepository(t.Context(), page.checkout)); !decided || allowed {
		t.Fatal("the checks answer was not saved")
	}
	if home := page.send(http.MethodGet, "/api/home", nil, http.StatusOK); !strings.Contains(home, `"ready":true`) {
		t.Fatalf("home %s", home)
	}
}

// A typed key is in no answer and no file until the setup is saved, and then
// only in the credential store.
func TestWebSetupKeepsTheKeyToItself(t *testing.T) {
	const variable = "OPEN_TRESTLE_PROVIDER_OPENROUTER"
	t.Setenv(variable, "")
	fakeOpenRouter(t, initOpenRouterModels()...)
	report := &keyCheckReport{}
	previous := usageOpenRouterTransport
	usageOpenRouterTransport = report
	t.Cleanup(func() { usageOpenRouterTransport = previous })
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	stdout := captureOutput(t)
	store, err := providerCredentialDirectory()
	if err != nil {
		t.Fatal(err)
	}
	secret := func(keys ...string) {
		t.Helper()
		for _, key := range keys {
			for start := 0; start+12 <= len(key); start++ {
				if page.says(key[start : start+12]) {
					t.Fatalf("an answer holds part of the key: %q", key[start:start+12])
				}
			}
			if end := key[len(key)-4:]; page.says(end+`"`) && (page.state.Key == nil || page.state.Key.Ending != end) {
				t.Fatal("an answer shows the end of a key that is not the entered one")
			}
		}
		if providerSessionKey(variable) != "" {
			t.Fatal("the key is in use before it is saved")
		}
		initAssertAbsent(t, store)
		initAssertKeyAbsent(t, page.home, page.checkout, os.Getenv("XDG_STATE_HOME"))
	}

	page.begin()
	page.send(http.MethodPost, "/api/setup/key", page.form(map[string]any{"key": remoteTestKey}), http.StatusBadRequest)
	page.setupCommits("openrouter")
	if page.state.Key == nil || page.state.Key.Set != "" || page.state.Key.Entered != 0 {
		t.Fatalf("key %+v", page.state.Key)
	}
	for _, refused := range []struct{ key, problem string }{
		{"spaces in a key", "That is not a usable API key"},
		{strings.Repeat("x", 4097), secretTooLong},
		{strings.Repeat("pasted-twice-", 2), "the same text twice"},
		{initRefusedTestKey, "OpenRouter refused this key (OpenRouter answered with HTTP status 401)"},
	} {
		page.do("key", map[string]any{"key": refused.key})
		if !strings.Contains(page.state.Key.Problem, refused.problem) || page.state.Key.Entered != 0 {
			t.Fatalf("%.20s: %+v", refused.key, page.state.Key)
		}
	}
	page.do("key", map[string]any{"key": " " + remoteTestKey + " "})
	if page.state.Key.Problem != "" || page.state.Key.Entered != len(remoteTestKey) || page.state.Key.Ending != "tial" || !strings.HasPrefix(page.state.Key.Checked, "OpenRouter accepted the key") {
		t.Fatalf("key %+v", page.state.Key)
	}
	secret(remoteTestKey, initRefusedTestKey)

	// The key outlives a page reload, without its text, and ends with another
	// provider or the session.
	page.read(page.send(http.MethodGet, "/api/setup", nil, http.StatusOK))
	if page.state.Key.Entered != len(remoteTestKey) {
		t.Fatalf("after a reload: %+v", page.state.Key)
	}
	initFakeModelList(t)
	page.answer(1, map[string]string{"provider": "opencode-go"})
	page.answer(1, map[string]string{"provider": "openrouter"})
	if page.state.Key.Entered != 0 {
		t.Fatal("the key outlived its provider")
	}
	page.do("key", map[string]any{"key": remoteTestKey})
	page.cancel()
	page.begin()
	page.setupCommits("openrouter")
	if page.state.Key.Entered != 0 {
		t.Fatal("the key outlived its session")
	}

	page.do("key", map[string]any{"key": remoteTestKey})
	page.answer(5, map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier", "spending-limit": "none"})
	page.at(5)
	if row := page.row(page.state.Summary, "Key"); !strings.HasPrefix(row.Value, variable+" (to be saved in ") {
		t.Fatalf("summary %+v", row)
	}
	secret(remoteTestKey, initRefusedTestKey)
	saved := page.do("save", nil).Saved
	if !saved.Ready || !strings.HasPrefix(page.row(saved.Rows, "Key").Value, "Saved the key for "+variable+" in ") {
		t.Fatalf("saved %+v", saved)
	}
	if content := stringMustRead(t, filepath.Join(store, variable)); content != remoteTestKey || !privateTestFile(t, filepath.Join(store, variable)) {
		t.Fatal("the credential store does not hold the key privately")
	}
	page.send(http.MethodGet, "/api/home", nil, http.StatusOK)
	page.send(http.MethodGet, "/api/doctor", nil, http.StatusOK)
	if page.says(remoteTestKey[:12]) || page.says(remoteTestKey[12:24]) {
		t.Fatal("an answer holds part of the key")
	}
	initAssertKeyAbsent(t, page.home, page.checkout, os.Getenv("XDG_STATE_HOME"))
	if providerSessionKey(variable) != "" || strings.Contains(stdout(), remoteTestKey) {
		t.Fatal("the key is in this process or its output")
	}
}

// A key in the environment is used as it is: none is asked for or saved.
func TestWebSetupWithAKeyInTheEnvironment(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", remoteTestKey)
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("openrouter")
	page.send(http.MethodPost, "/api/setup/key", page.form(map[string]any{"key": remoteTestKey}), http.StatusBadRequest)
	store, _ := providerCredentialDirectory()
	initAssertAbsent(t, store)
}

// The session keeps a key that cannot be saved for its reviews, and says so.
func TestWebSetupReportsWhatCouldNotBeSaved(t *testing.T) {
	const variable = "OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD"
	t.Setenv(variable, "")
	initFakeModelList(t, "gemma4:31b", "qwen3.5:397b")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	previous := providerCredentialDirectory
	blocked := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	providerCredentialDirectory = func() (string, error) { return blocked, nil }
	t.Cleanup(func() { providerCredentialDirectory = previous })
	page.begin()
	page.setupCommits("ollama-cloud")
	if page.state.Hint == nil || !slices.Equal(page.state.Hint.Commands, []string{"ollama signin"}) || len(page.state.Routes) != 0 {
		t.Fatalf("hint %+v", page.state.Hint)
	}
	page.do("key", map[string]any{"key": remoteTestKey})
	page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "qwen3.5:397b", "context-tokens": "128000", "output-tokens": "8192"})
	page.at(5)
	saved := page.do("save", nil).Saved
	row := page.row(saved.Rows, "Key")
	// It says that the key was not saved, where it would have been, and how
	// to save it later.
	if row.State != "fail" || !strings.HasPrefix(row.Value, "The key was not saved in "+providerCredentialDisplayDirectory()+" (") || !strings.Contains(row.Value, "uses it until it stops") || !slices.Equal(row.Next, []string{"trestle keys set " + variable}) || providerSessionKey(variable) != remoteTestKey {
		t.Fatalf("row %+v", row)
	}
	if page.says(remoteTestKey[:12]) {
		t.Fatal("an answer holds part of the key")
	}
	if !setupExists(defaultSetupDirectory(page.checkout)) {
		t.Fatal("the setup was not saved")
	}
	// A new key for the saved setup that cannot be saved leaves the current
	// one, and says where it would have gone and how to save it.
	page.begin()
	page.do("key", map[string]any{"key": remoteTestKey + "-new"})
	if notice := page.state.Notice; notice == nil || !notice.Warning || !strings.HasPrefix(notice.Text, "The new key was not saved in "+providerCredentialDisplayDirectory()+" (") || !strings.HasSuffix(notice.Text, "run trestle keys set "+variable+".") || providerSessionKey(variable) != remoteTestKey {
		t.Fatalf("notice %+v", page.state.Notice)
	}
}

func TestWebSetupAsksWhatTheModelListDoesNotSay(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", remoteTestKey)
	calls := initFakeModelList(t, "gemma4:31b", "qwen3.5:397b", "qwen3-coder:7b")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("ollama-cloud")
	if len(*calls) != 0 {
		t.Fatalf("read %v before the models step", *calls)
	}
	page.answer(3, nil)
	if page.state.Step != 2 || !page.question("generation-model").Missing || page.question("generation-model").Problem != "" {
		t.Fatalf("step %d %+v", page.state.Step, page.state.Questions)
	}
	if family := page.state.Finder[1].Family; family != "Qwen" {
		t.Fatalf("family %q", family)
	}
	for _, refused := range []struct{ model, problem string }{
		{"gemma4:31b", "That is the same model as the finder."},
		{"has a space", "A model ID has no spaces"},
		{"sk-something", "That looks like an API key"},
	} {
		page.answer(3, map[string]string{"generation-model": "gemma4:31b", "verification-model": refused.model})
		if got := page.question("verification-model"); page.state.Step != 2 || !strings.Contains(got.Problem, refused.problem) {
			t.Fatalf("%s: step %d %+v", refused.model, page.state.Step, got)
		}
	}
	page.answer(3, map[string]string{"generation-model": "qwen3.5:397b", "verification-model": "qwen3-coder:7b"})
	if page.state.Step != 2 || !page.question("context-tokens").Missing || !page.question("output-tokens").Missing || page.question("per-token").Value != "no" {
		t.Fatalf("step %d %+v", page.state.Step, page.state.Questions)
	}
	for _, note := range []string{"The finder and the checker are both Qwen models.", "qwen3-coder:7b looks like a small model"} {
		if !page.says(note) {
			t.Errorf("no note %q", note)
		}
	}
	page.answer(3, map[string]string{"context-tokens": "4096", "output-tokens": "8192"})
	if got := page.question("context-tokens"); !strings.Contains(got.Problem, "at least 8192 tokens") || got.Value != "4096" {
		t.Fatalf("context %+v", got)
	}
	page.answer(3, map[string]string{"context-tokens": "128000", "per-token": "yes"})
	if !page.question("input-micro-usd-per-million-tokens").Missing || !page.question("output-micro-usd-per-million-tokens").Missing {
		t.Fatalf("prices are not asked for: %+v", page.state.Questions)
	}
	page.answer(4, map[string]string{"input-micro-usd-per-million-tokens": "0.5", "output-micro-usd-per-million-tokens": "$2", "spending-limit": "a lot"})
	if got := page.question("spending-limit"); page.state.Step != 3 || !strings.Contains(got.Problem, "Type an amount in US dollars") {
		t.Fatalf("step %d %+v", page.state.Step, got)
	}
	page.answer(5, map[string]string{"spending-limit": "7.50", "checks": "yes"})
	page.at(5)
	if row := page.row(page.state.Summary, "Cost"); !strings.HasPrefix(row.Value, "$0.50 in · $2.00 out per million tokens") {
		t.Fatalf("cost %+v", row)
	}
	// Other models ask for their own limits and prices again.
	page.answer(5, map[string]string{"verification-model": "gemma4:31b"})
	if page.state.Step != 2 || !page.question("context-tokens").Missing || !page.question("input-micro-usd-per-million-tokens").Missing {
		t.Fatalf("step %d %+v", page.state.Step, page.state.Questions)
	}
	page.answer(5, map[string]string{"context-tokens": "128000", "output-tokens": "8192", "per-token": "no"})
	page.at(5)
	if page.state.Spending.Unset == "" || page.question("spending-limit").Name != "" {
		t.Fatalf("spending %+v", page.state.Spending)
	}
	saved := page.do("save", nil).Saved
	if !saved.Ready || page.row(saved.Rows, "Checks").Value != "Repository checks are on." {
		t.Fatalf("saved %+v", saved)
	}
	if len(*calls) != 1 {
		t.Fatalf("the list was read %d times", len(*calls))
	}
}

func TestWebSetupWithoutZeroDataRetentionNeedsConsent(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", remoteTestKey)
	fakeOpenRouter(t, initOpenRouterModels()...)
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("openrouter")
	page.answer(5, map[string]string{"generation-model": "vendor/generator", "verification-model": fakeORNoZDR.id})
	consent := page.question("without-zdr")
	if page.state.Step != 2 || !consent.Missing || consent.Kind != "yesno" || !page.says(fakeORNoZDR.id+" has no zero-data-retention endpoint on OpenRouter.") {
		t.Fatalf("step %d %+v", page.state.Step, consent)
	}
	page.answer(5, map[string]string{"without-zdr": "yes"})
	page.at(5)
	if row := page.row(page.state.Summary, "Runs on"); row.Value != "OpenRouter, zero data retention not required by Open Trestle" {
		t.Fatalf("runs on %+v", row)
	}
	// The consent was for that model.
	page.answer(5, map[string]string{"verification-model": "other/verifier"})
	page.at(5)
	if page.question("without-zdr").Name != "" || page.row(page.state.Summary, "Runs on").Value != "OpenRouter, zero data retention required on every request" {
		t.Fatalf("summary %+v", page.state.Summary)
	}
}

func TestWebSetupReadsAFailedModelListAgainOnRequest(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", remoteTestKey)
	fake := fakeOpenRouter(t, initOpenRouterModels()...)
	models := fake.models
	fake.models = ""
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("openrouter")
	page.answer(2, nil)
	page.at(2)
	if len(page.state.Finder) != 0 || !page.says("Could not read OpenRouter's API") {
		t.Fatalf("models %+v notes %+v", page.state.Finder, page.state.Notes)
	}
	requests := len(fake.requests)
	page.answer(2, map[string]string{"generation-model": "vendor/generator"})
	if len(fake.requests) != requests {
		t.Fatal("the failed list was read again without a request")
	}
	fake.models = models
	page.do("reload", nil)
	page.at(2)
	if len(page.state.Finder) == 0 || page.question("generation-model").Value != "vendor/generator" {
		t.Fatalf("after a reload: %+v", page.state.Questions)
	}

	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", remoteTestKey)
	previous := initListModels
	t.Cleanup(func() { initListModels = previous })
	initListModels = func(context.Context, modelcatalog.Source, bool, modelcatalog.CredentialResolver) ([]modelcatalog.Model, error) {
		return nil, io.ErrUnexpectedEOF
	}
	page.answer(1, map[string]string{"provider": "ollama-cloud"})
	page.answer(2, nil)
	page.at(2)
	if !page.says("Could not read the model list. Type each model ID exactly instead (format: name:tag).") {
		t.Fatalf("notes %+v", page.state.Notes)
	}
}

func TestWebSetupOfLocalServers(t *testing.T) {
	checkout, generation, verification, f := initLocalModelServers(t, false)
	page := setupPageFor(t, checkout, systemSetupClock{})
	page.begin()
	page.setupCommits("local")
	if len(page.state.Servers) != len(initLocalServers) || page.state.Servers[0].Models != 0 || !page.question("endpoint").Missing {
		t.Fatalf("servers %+v", page.state.Servers)
	}
	page.answer(2, map[string]string{"endpoint": "http://localhost:1/v1"})
	if got := page.question("endpoint"); page.state.Step != 1 || !strings.Contains(got.Problem, "127.0.0.1") {
		t.Fatalf("step %d %+v", page.state.Step, got)
	}
	// One server that answers is used without a question.
	initFakeLocalServers = []initLocalServer{{name: "llama.cpp", endpoint: generation, models: []modelcatalog.Model{{Selector: f.generation.model}}}}
	t.Cleanup(func() { initFakeLocalServers = nil })
	page.answer(1, map[string]string{"endpoint": ""})
	page.do("reload", nil)
	if got := page.question("endpoint"); got.Missing || got.Value != generation || page.state.Servers[0].Models != 1 {
		t.Fatalf("endpoint %+v servers %+v", got, page.state.Servers)
	}
	// It offers one model, so the checker's server is asked for.
	page.answer(3, map[string]string{"generation-model": f.generation.model})
	if page.state.Step != 2 || !page.question("verification-endpoint").Missing || !page.says("This server offers one model.") {
		t.Fatalf("step %d %+v", page.state.Step, page.state.Questions)
	}
	page.answer(2, map[string]string{"verification-endpoint": verification})
	if page.state.SameModels || len(page.state.Checker) != 1 || page.state.Checker[0].ID != f.verification.model || len(page.state.Finder) != 1 {
		t.Fatalf("checker models %+v", page.state.Checker)
	}
	page.answer(5, map[string]string{"verification-model": f.verification.model})
	page.at(5)
	if page.state.Probe == "" || page.state.Key != nil || page.state.Spending.Unset == "" || page.state.Declarations[0].Title != "your local models" {
		t.Fatalf("step 5 %+v", page.state)
	}
	saved := page.do("save", nil).Saved
	if !saved.Ready || page.row(saved.Checks, "Test requests to both models (optional; not sent)").State != "optional" {
		t.Fatalf("saved %+v", saved)
	}
	if calls, _ := f.generation.snapshot(); calls != 0 {
		t.Fatalf("the finder received %d requests", calls)
	}
}

func TestWebSetupThroughASignedInOllama(t *testing.T) {
	previous := ollamaReadTags
	t.Cleanup(func() { ollamaReadTags = previous })
	var tags []ollamaTag
	answered := true
	ollamaReadTags = func(context.Context, string) ([]ollamaTag, bool, error) {
		if !answered {
			return nil, false, errOllamaTagsUnavailable
		}
		return tags, true, nil
	}
	previousProbe := ollamaSigninProbe
	t.Cleanup(func() { ollamaSigninProbe = previousProbe })
	ollamaSigninProbe = func(context.Context, string, string) (ollamaProbeOutcome, string) {
		t.Error("setup in the browser sent the sign-in test message unasked")
		return ollamaProbeFailed, ""
	}
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("ollama-cloud")
	if len(page.state.Routes) != 2 || page.state.Hint != nil {
		t.Fatalf("routes %+v", page.state.Routes)
	}
	page.answer(2, map[string]string{"provider": ollamaSigninProvider})
	if page.state.Destination != initOllamaSigninRoute || page.state.Key != nil {
		t.Fatalf("destination %q", page.state.Destination)
	}
	problem := page.state.Problem
	if page.state.Step != 2 || problem == nil || !problem.Again || !slices.Contains(problem.Commands, "ollama signin") || !strings.Contains(problem.Text, "lists 0 Ollama Cloud models") {
		t.Fatalf("step %d problem %+v", page.state.Step, problem)
	}
	answered = false
	page.do("reload", nil)
	if problem := page.state.Problem; problem == nil || !slices.Equal(problem.Commands, []string{"ollama serve"}) {
		t.Fatalf("problem %+v", problem)
	}
	answered = true
	for _, name := range []string{"gpt-oss:120b-cloud", "qwen3-coder:480b-cloud"} {
		tags = append(tags, ollamaTag{Name: name, Model: name, RemoteHost: ollamaCloudRemoteHost, ContextLength: 131072})
	}
	page.do("reload", nil)
	page.at(2)
	page.answer(3, map[string]string{"generation-model": "gpt-oss:120b-cloud", "verification-model": "missing:cloud"})
	if got := page.question("verification-model"); !strings.Contains(got.Problem, "is not one of the Ollama Cloud models") || strings.Contains(got.Problem, "trestle init") {
		t.Fatalf("checker %+v", got)
	}
	page.answer(5, map[string]string{"verification-model": "qwen3-coder:480b-cloud"})
	if got := page.question("context-tokens"); page.state.Step != 2 || got.Value != "131072" {
		t.Fatalf("context %+v", got)
	}
	page.answer(5, map[string]string{"context-tokens": "131072", "output-tokens": "8192"})
	page.at(5)
	if saved := page.do("save", nil).Saved; !saved.Ready {
		t.Fatalf("saved %+v", saved)
	}
}

func TestWebSetupOfOpenCodeGoNeedsEvidence(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENCODE_GO", remoteTestKey)
	initFakeModelList(t, "vendor/generator", "other/verifier")
	pages := initFakeEvidence(t, map[string]string{"https://evidence.fixture.invalid/broker": "redirect:https://evidence.fixture.invalid/moved", "https://evidence.fixture.invalid/moved": "broker terms"})
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("opencode-go")
	page.answer(5, map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier", "context-tokens": "128000", "output-tokens": "8192"})
	page.at(5)
	if len(page.state.Declarations) != 0 || !page.question("broker-evidence-url").Missing || page.question("broker-evidence-url").Kind != "evidence" || page.question("account-evidence-url").Kind != "text" {
		t.Fatalf("questions %+v", page.state.Questions)
	}
	page.send(http.MethodPost, "/api/setup/save", page.form(nil), http.StatusBadRequest)
	page.answer(5, map[string]string{"broker-evidence-url": "https://evidence.fixture.invalid/broker", "account-evidence-url": "http://insecure.invalid/", "account-evidence-digest": "short"})
	if page.question("account-evidence-url").Problem == "" || page.question("account-evidence-digest").Problem == "" || len(pages.requests) != 0 {
		t.Fatalf("questions %+v", page.state.Questions)
	}
	page.send(http.MethodPost, "/api/setup/fetch", page.form(map[string]any{"question": "account-evidence-url"}), http.StatusBadRequest)
	page.do("fetch", map[string]any{"question": "broker-evidence-url"})
	// The page was redirected; nothing is recorded before it is confirmed.
	if got := page.question("broker-evidence-url"); got.Fetched != initSHA256("broker terms") || got.FetchedFrom != "https://evidence.fixture.invalid/moved" || got.FetchedBytes != 12 || page.question("broker-evidence-record").Value != "no" || !page.question("broker-evidence-digest").Missing {
		t.Fatalf("fetched %+v", page.state.Questions)
	}
	page.answer(5, map[string]string{"broker-evidence-record": "yes"})
	if page.question("broker-evidence-digest").Name != "" {
		t.Fatalf("questions %+v", page.state.Questions)
	}
	// Another address has to be fetched and confirmed again.
	page.answer(5, map[string]string{"broker-evidence-url": "https://evidence.fixture.invalid/other"})
	page.answer(5, map[string]string{"broker-evidence-url": "https://evidence.fixture.invalid/broker"})
	if page.question("broker-evidence-record").Value != "no" {
		t.Fatalf("questions %+v", page.state.Questions)
	}
	page.answer(5, map[string]string{"broker-evidence-record": "yes"})
	page.answer(5, map[string]string{"generation-model-evidence-url": "https://evidence.fixture.invalid/missing"})
	page.do("fetch", map[string]any{"question": "generation-model-evidence-url"})
	if got := page.question("generation-model-evidence-url"); !strings.Contains(got.Problem, "Could not fetch the page") {
		t.Fatalf("fetched %+v", got)
	}
	page.answer(5, map[string]string{
		"account-evidence-url": "https://evidence.fixture.invalid/account", "account-evidence-digest": remoteTestDigest,
		"generation-model-evidence-digest":   remoteTestDigest,
		"verification-model-evidence-url":    "https://evidence.fixture.invalid/verifier",
		"verification-model-evidence-digest": remoteTestDigest, "valid-days": "400",
	})
	if got := page.question("valid-days"); !strings.Contains(got.Problem, "from 1 to 365") {
		t.Fatalf("days %+v", got)
	}
	page.answer(5, map[string]string{"valid-days": "10"})
	page.at(5)
	if len(page.state.Declarations) != 2 {
		t.Fatalf("declarations %+v questions %+v", page.state.Declarations, page.state.Questions)
	}
	if saved := page.do("save", nil).Saved; !saved.Ready {
		t.Fatalf("saved %+v", saved)
	}
	if routes := initDecodedEvidence(t, stringMustRead(t, filepath.Join(defaultSetupDirectory(page.checkout), "routes.json"))); !strings.Contains(routes, initSHA256("broker terms")) || !strings.Contains(routes, "https://evidence.fixture.invalid/moved") {
		t.Fatalf("evidence %s", routes)
	}
}

// savedSetup makes a setup in a terminal and returns its folder.
func savedSetup(t *testing.T, page *setupPage) string {
	t.Helper()
	result := runInitScriptAsIs(t, page.checkout, []string{"--no-input", "--base", "refs/heads/base", "--head", "refs/heads/review", "--provider", "ollama-cloud", "--generation-model", "gemma4:31b", "--verification-model", "qwen3.5:397b", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--declare-remote-route"})
	dir := defaultSetupDirectory(page.checkout)
	if !setupExists(dir) {
		t.Fatalf("exit=%d\n%s\n%s", result.code, result.stdout, result.stderr)
	}
	return dir
}

func TestWebSetupChangesASavedSetup(t *testing.T) {
	const variable = "OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD"
	t.Setenv(variable, "")
	initFakeModelList(t, "gemma4:31b", "qwen3.5:397b", "kimi-k3:1t")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	dir := savedSetup(t, page)
	before := setupFiles(t, dir)
	page.begin()
	labels := []string{}
	for _, change := range page.state.Changes {
		labels = append(labels, change.Setting)
	}
	if page.state.Phase != "choose" || !slices.Equal(labels, []string{"route", "key", "spending", "checks"}) || page.state.Changes[2].Value != "none" || page.state.Changes[3].Value != "not asked yet" {
		t.Fatalf("changes %+v", page.state.Changes)
	}
	page.do("reload", nil)
	if page.state.Saved == nil || page.state.Saved.Ready {
		t.Fatalf("checks %+v", page.state.Saved)
	}
	page.do("key", map[string]any{"key": "not a key"})
	if page.state.Key.Problem == "" {
		t.Fatalf("key %+v", page.state.Key)
	}
	page.do("key", map[string]any{"key": remoteTestKey})
	if page.state.Notice == nil || page.state.Notice.Warning || !strings.Contains(page.state.Notice.Text, "Saved the key for "+variable) || providerKeyStatus(variable).source != providerKeyFromStore {
		t.Fatalf("notice %+v", page.state.Notice)
	}
	page.do("change", map[string]any{"setting": "spending", "value": "12"})
	if page.state.Changes[2].Proposed != "12.00" || !strings.Contains(page.state.Notice.Text, "Saved a $12.00 monthly limit") {
		t.Fatalf("limit %+v %+v", page.state.Changes[2], page.state.Notice)
	}
	page.do("change", map[string]any{"setting": "spending", "value": "lots"})
	if !page.state.Notice.Warning {
		t.Fatalf("notice %+v", page.state.Notice)
	}
	page.do("change", map[string]any{"setting": "spending", "value": " "})
	if page.state.Changes[2].Proposed != "12.00" {
		t.Fatalf("an empty amount changed the limit: %+v", page.state.Changes[2])
	}
	page.do("change", map[string]any{"setting": "spending", "value": "none"})
	page.do("change", map[string]any{"setting": "checks", "value": "yes"})
	if page.state.Changes[2].Value != "none" || page.state.Changes[3].Value != "on" {
		t.Fatalf("changes %+v", page.state.Changes)
	}
	page.send(http.MethodPost, "/api/setup/change", page.form(map[string]any{"setting": "owner", "value": "x"}), http.StatusBadRequest)

	// Another route is a new setup in a new folder; the saved one stays.
	page.read(page.send(http.MethodGet, "/api/setup", nil, http.StatusOK))
	page.do("change", map[string]any{"setting": "route"})
	if page.state.Provider != "" || page.state.Current != "ollama-cloud" || page.state.Phase != "steps" {
		t.Fatalf("state %+v", page.state)
	}
	page.answer(1, map[string]string{"base": "base", "head": "review", "provider": "ollama-cloud"})
	page.answer(2, nil)
	if page.question("generation-model").Value != "gemma4:31b" || page.question("verification-model").Value != "qwen3.5:397b" {
		t.Fatalf("questions %+v", page.state.Questions)
	}
	page.answer(5, map[string]string{"verification-model": "kimi-k3:1t", "context-tokens": "1", "output-tokens": "1"})
	if page.state.Step != 2 || page.question("context-tokens").Value != "" {
		t.Fatalf("limits of the earlier pair: %+v", page.question("context-tokens"))
	}
	page.answer(5, map[string]string{"context-tokens": "128000", "output-tokens": "8192"})
	page.at(5)
	if page.row(page.state.Summary, "Checks").Value != "on" {
		t.Fatalf("summary %+v", page.state.Summary)
	}
	// trestle init in a terminal took the folder meanwhile.
	taken := runInitScriptAsIs(t, page.checkout, []string{"--directory", dir + "-2", "--no-input", "--base", "refs/heads/base", "--head", "refs/heads/review", "--provider", "ollama-cloud", "--generation-model", "gemma4:31b", "--verification-model", "qwen3.5:397b", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--declare-remote-route"})
	if !setupExists(dir + "-2") {
		t.Fatalf("exit=%d %s", taken.code, taken.stderr)
	}
	page.do("save", nil)
	if page.state.Phase != "steps" || page.state.Problem == nil || !strings.Contains(page.state.Problem.Text, "Nothing was changed yet") || !strings.HasSuffix(page.state.Folder, "-3") {
		t.Fatalf("state %+v", page.state)
	}
	saved := page.do("save", nil).Saved
	if !saved.Ready || !setupExists(dir+"-3") {
		t.Fatalf("saved %+v", saved)
	}
	for name, content := range setupFiles(t, dir) {
		if content != before[name] {
			t.Errorf("%s of the saved setup changed", name)
		}
	}
	if discovered := discoverSetupDirectory(t.Context(), page.checkout); discovered != dir+"-3" {
		t.Fatalf("reviews use %s", discovered)
	}
}

// A setup that trestle init saved in a terminal meanwhile is not overwritten.
func TestWebSetupDoesNotOverwriteASetupMadeMeanwhile(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", remoteTestKey)
	initFakeModelList(t, "gemma4:31b", "kimi-k3:1t")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("ollama-cloud")
	page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "kimi-k3:1t", "context-tokens": "128000", "output-tokens": "8192", "checks": "yes"})
	page.at(5)
	dir := savedSetup(t, page)
	before := setupFiles(t, dir)
	page.do("save", nil)
	if page.state.Phase != "steps" || page.state.Problem == nil || !strings.Contains(page.state.Problem.Text, "another setup was saved") {
		t.Fatalf("state %+v", page.state)
	}
	for name, content := range setupFiles(t, dir) {
		if content != before[name] {
			t.Errorf("%s changed", name)
		}
	}
	if allowed, _ := readChecksConsent(dir, checksRepository(t.Context(), page.checkout)); allowed {
		t.Error("the refused setup saved its checks answer")
	}
}

// A refused save leaves nothing behind and can be tried again.
func TestWebSetupSaveRefused(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", remoteTestKey)
	initFakeModelList(t, "gemma4:31b", "kimi-k3:1t")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("ollama-cloud")
	page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "kimi-k3:1t", "context-tokens": "128000", "output-tokens": "8192"})
	page.at(5)
	blocked := filepath.Join(page.home, ".local")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	page.do("save", nil)
	if page.state.Phase != "steps" || page.state.Problem == nil || !strings.Contains(page.state.Problem.Text, "is not a folder. Move it away and check again") {
		t.Fatalf("state %+v", page.state)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
		t.Fatalf("saved %+v problem %+v", saved, page.state.Problem)
	}
	bootstrap := stringMustRead(t, filepath.Join(defaultSetupDirectory(page.checkout), "bootstrap.json"))
	if strings.Count(bootstrap, "declare-remote-route") > 1 {
		t.Fatalf("a declaration was recorded twice: %s", bootstrap)
	}
}

func TestWebSetupStopsWhereThereIsNothingToSetUp(t *testing.T) {
	page := setupPageFor(t, "", systemSetupClock{})
	page.begin()
	if page.state.Phase != "blocked" || !strings.Contains(page.state.Problem.Text, "not inside a Git checkout") {
		t.Fatalf("state %+v", page.state)
	}
	page.send(http.MethodPost, "/api/setup/answers", page.form(map[string]any{"step": 1}), http.StatusBadRequest)
	page.cancel()

	checkout := remoteBootstrapCheckout(t)
	review, _, err := initGit(t.Context(), checkout, "rev-parse", "refs/heads/review")
	if err != nil {
		t.Fatal(err)
	}
	checkoutGit(t, checkout, "update-ref", "refs/heads/main", review)
	same := setupPageFor(t, checkout, systemSetupClock{})
	same.begin()
	if base := same.question("base"); same.state.Step != 1 || !strings.Contains(base.Problem, "are the same commit") {
		t.Fatalf("base %+v", base)
	}
	same.answer(1, map[string]string{"base": "nowhere", "provider": "openrouter"})
	if base := same.question("base"); !strings.Contains(base.Problem, "Git does not know that branch") {
		t.Fatalf("base %+v", base)
	}
	same.answer(1, map[string]string{"base": "base"})
	if base := same.question("base"); base.Problem != "" || base.Missing {
		t.Fatalf("base %+v", base)
	}
}

func TestWebSetupOfABuildWithoutAScanner(t *testing.T) {
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	previous := setupBootstrapScannerPrerequisite
	setupBootstrapScannerPrerequisite = func() error { return secretscan.ErrHelperNotPinned }
	t.Cleanup(func() { setupBootstrapScannerPrerequisite = previous })
	page.begin()
	if page.state.Scanner == nil || !slices.Equal(page.state.Scanner.Commands, []string{"python3 tools/package_secret_scanner.py --development DIR"}) {
		t.Fatalf("scanner %+v", page.state.Scanner)
	}
	page.setupCommits("openrouter")
	page.answer(2, nil)
	if page.state.Step != 1 || !page.question("anyway").Missing {
		t.Fatalf("step %d %+v", page.state.Step, page.state.Questions)
	}
	fakeOpenRouter(t, initOpenRouterModels()...)
	page.answer(2, map[string]string{"anyway": "yes"})
	page.at(2)
}

// The session ends with the server, and is refused while a review runs.
func TestWebSetupSessionEnds(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", "")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("openrouter")
	page.send(http.MethodPost, "/api/setup", nil, http.StatusConflict)
	page.send(http.MethodPost, "/api/setup/answers", map[string]any{"session": page.state.Session, "revision": page.state.Revision - 1, "step": 1}, http.StatusConflict)
	page.send(http.MethodPost, "/api/setup/answers", page.form(map[string]any{"step": 1, "answers": map[string]string{"owner": "x"}}), http.StatusBadRequest)
	page.stopServer()
	<-page.serverStopped
	page.serve(setupBackend{terminalBackend{checkout: page.checkout}, systemSetupClock{}})
	page.read(page.send(http.MethodGet, "/api/setup", nil, http.StatusOK))
	if page.open {
		t.Fatal("the session outlived the server")
	}
	if entries, err := fs.ReadDir(os.DirFS(page.home), "."); err != nil || len(entries) != 0 {
		t.Fatalf("a canceled setup wrote %v", entries)
	}
}

// captureOutput returns what this process wrote on standard output and
// standard error since.
func captureOutput(t *testing.T) func() string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = file, file
	t.Cleanup(func() {
		os.Stdout, os.Stderr = stdout, stderr
		file.Close()
	})
	return func() string {
		content, err := os.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
}

// An answer that the picked provider does not ask for is not used, whatever a
// page sends.
func TestWebSetupIgnoresAnswersOfAnotherProvider(t *testing.T) {
	previous := ollamaReadTags
	t.Cleanup(func() { ollamaReadTags = previous })
	asked := []string{}
	ollamaReadTags = func(_ context.Context, endpoint string) ([]ollamaTag, bool, error) {
		asked = append(asked, endpoint)
		return nil, true, nil
	}
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("local")
	page.answer(1, map[string]string{"provider": "ollama-cloud", "endpoint": "http://127.0.0.1:9/v1", "spending-limit": "1"})
	page.answer(1, map[string]string{"endpoint": "http://127.0.0.1:9/v1", "valid-days": "3"})
	page.answer(2, map[string]string{"provider": ollamaSigninProvider, "endpoint": "http://127.0.0.1:9/v1"})
	for _, endpoint := range asked {
		if endpoint != ollamaSigninDefaultBaseURL {
			t.Fatalf("asked %s", endpoint)
		}
	}
	page.send(http.MethodPost, "/api/setup/answers", page.form(map[string]any{"step": 1, "answers": map[string]string{"provider": "somewhere"}}), http.StatusBadRequest)
	if page.says("--provider") {
		t.Fatal("the page was told about a flag")
	}
}

// waitForServer fails the test unless the server stops soon.
func (p *setupPage) waitForServer() {
	p.t.Helper()
	select {
	case <-p.serverStopped:
	case <-time.After(30 * time.Second):
		p.t.Fatal("the server did not stop")
	}
}

// trySave saves without an answer to wait for.
func (p *setupPage) trySave() {
	encoded, _ := json.Marshal(p.form(nil))
	request, _ := http.NewRequest(http.MethodPost, p.address+"/api/setup/save", bytes.NewReader(encoded))
	request.Header.Set("Authorization", "Bearer "+p.token)
	if response, err := http.DefaultClient.Do(request); err == nil {
		response.Body.Close()
	}
}

// Stopping the server during a save leaves the whole setup: the folder, the
// limit, the key and the checks answer.
func TestWebSetupSaveOutlivesTheServer(t *testing.T) {
	const variable = "OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD"
	t.Setenv(variable, "")
	initFakeModelList(t, "gemma4:31b", "kimi-k3:1t")
	clock := &setupClockHook{at: time.Now().UTC().Truncate(time.Second)}
	page := setupPageFor(t, remoteBootstrapCheckout(t), clock)
	page.begin()
	page.setupCommits("ollama-cloud")
	page.do("key", map[string]any{"key": remoteTestKey})
	page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "kimi-k3:1t", "context-tokens": "128000", "output-tokens": "8192", "per-token": "yes", "input-micro-usd-per-million-tokens": "1", "output-micro-usd-per-million-tokens": "2", "spending-limit": "9", "checks": "yes"})
	page.at(5)
	clock.hook = page.stopServer
	page.trySave()
	page.waitForServer()
	dir := defaultSetupDirectory(page.checkout)
	scope, _ := spending.NewScope("ollama-cloud", variable)
	store, err := usageStore()
	if err != nil {
		t.Fatal(err)
	}
	limit, found, err := store.Limit(scope)
	allowed, decided := readChecksConsent(dir, checksRepository(t.Context(), page.checkout))
	if !setupExists(dir) || err != nil || !found || limit.AmountMicroUSD != 9_000_000 || !allowed || !decided || providerKeyStatus(variable).source != providerKeyFromStore {
		t.Fatalf("setup %v, limit %v (%v), checks %v, key %s", setupExists(dir), found, err, allowed, providerKeyStatus(variable).where())
	}
	initAssertProtected(t, dir, "bootstrap.json", "routes.json", "policy.json", "NEXT-STEPS.txt")
}

// signinPage answers the steps of a setup through a signed-in Ollama, whose
// model list read runs during the last one.
func signinPage(t *testing.T, saving func(page *setupPage)) *setupPage {
	t.Helper()
	previous := ollamaReadTags
	t.Cleanup(func() { ollamaReadTags = previous })
	tags := []ollamaTag{}
	for _, name := range []string{"gpt-oss:120b-cloud", "qwen3-coder:480b-cloud"} {
		tags = append(tags, ollamaTag{Name: name, Model: name, RemoteHost: ollamaCloudRemoteHost, ContextLength: 131072})
	}
	var page *setupPage
	armed := false
	ollamaReadTags = func(context.Context, string) ([]ollamaTag, bool, error) {
		if armed {
			armed = false
			saving(page)
		}
		return tags, true, nil
	}
	page = setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("ollama-cloud")
	page.answer(1, map[string]string{"provider": ollamaSigninProvider})
	page.answer(5, map[string]string{"generation-model": "gpt-oss:120b-cloud", "verification-model": "qwen3-coder:480b-cloud", "context-tokens": "131072", "output-tokens": "8192", "checks": "yes"})
	page.at(5)
	armed = true
	return page
}

// The sign-in check sends its test message only when asked, says what it
// sends first, and says how it went.
func TestWebSetupChecksTheOllamaSigninWhenAsked(t *testing.T) {
	page := signinPage(t, func(*setupPage) {})
	previous := ollamaSigninProbe
	t.Cleanup(func() { ollamaSigninProbe = previous })
	sent := []string{}
	outcome, detail := ollamaProbeNotSignedIn, "HTTP 401"
	ollamaSigninProbe = func(_ context.Context, endpoint, model string) (ollamaProbeOutcome, string) {
		sent = append(sent, endpoint+" "+model)
		return outcome, detail
	}
	signin := page.state.Signin
	if signin == nil || !strings.Contains(signin.About, `"Reply with OK"`) || !strings.Contains(signin.About, "to gpt-oss:120b-cloud") || !strings.Contains(signin.About, "your Ollama plan") || signin.Result != "" || len(sent) != 0 {
		t.Fatalf("before a check: %+v, sent %v", signin, sent)
	}
	page.do("signin", nil)
	page.at(5)
	if signin := page.state.Signin; signin == nil || signin.OK || !strings.Contains(signin.Result, "is not signed in to Ollama Cloud (HTTP 401)") || !slices.Equal(signin.Commands, []string{"ollama signin"}) || !slices.Equal(sent, []string{ollamaSigninDefaultBaseURL + " gpt-oss:120b-cloud"}) {
		t.Fatalf("not signed in: %+v, sent %v", signin, sent)
	}
	outcome, detail = ollamaProbeSignedIn, ""
	page.do("signin", nil)
	page.at(5)
	if signin := page.state.Signin; !signin.OK || !strings.Contains(signin.Result, "is signed in: gpt-oss:120b-cloud answered") || len(sent) != 2 {
		t.Fatalf("signed in: %+v", signin)
	}
	// A finder that Ollama Cloud does not serve is chosen again.
	outcome, detail = ollamaProbeModelUnavailable, "HTTP 404"
	page.do("signin", nil)
	if got := page.question("generation-model"); page.state.Step != 2 || !strings.Contains(got.Problem, "does not serve gpt-oss:120b-cloud (HTTP 404)") || page.state.Signin.OK {
		t.Fatalf("step %d, finder %+v", page.state.Step, got)
	}
	page.answer(2, map[string]string{"generation-model": "qwen3-coder:480b-cloud", "verification-model": "gpt-oss:120b-cloud"})
	if got := page.question("generation-model"); got.Problem != "" || page.state.Signin == nil || page.state.Signin.Result != "" || len(sent) != 3 {
		t.Fatalf("another finder: %+v, sign-in %+v", got, page.state.Signin)
	}
	// There is nothing to check for another provider.
	page.answer(1, map[string]string{"provider": "openrouter"})
	page.send(http.MethodPost, "/api/setup/signin", page.form(nil), http.StatusBadRequest)
	if len(sent) != 3 {
		t.Fatalf("sent %v", sent)
	}
}

func TestWebSetupWritesTheFolderWhenTheServerStops(t *testing.T) {
	page := signinPage(t, func(page *setupPage) { page.stopServer() })
	page.trySave()
	page.waitForServer()
	dir := defaultSetupDirectory(page.checkout)
	if _, err := loadRepositorySetup(t.Context(), page.checkout, dir); err != nil {
		t.Fatalf("the folder is half written: %v", err)
	}
}

// A setup that another process finishes while this one is being written is
// not taken for this one's, and nothing of it is replaced.
func TestWebSetupDoesNotTakeACompetingSetupForItsOwn(t *testing.T) {
	var before map[string]string
	page := signinPage(t, func(page *setupPage) { before = setupFiles(t, savedSetup(t, page)) })
	page.do("save", nil)
	if page.state.Phase != "steps" || page.state.Problem == nil || !strings.Contains(page.state.Problem.Text, "different content") {
		t.Fatalf("phase %s problem %+v", page.state.Phase, page.state.Problem)
	}
	dir := defaultSetupDirectory(page.checkout)
	for name, content := range setupFiles(t, dir) {
		if content != before[name] {
			t.Errorf("%s of the other setup changed", name)
		}
	}
	if allowed, _ := readChecksConsent(dir, checksRepository(t.Context(), page.checkout)); allowed {
		t.Error("the checks answer of the other setup was replaced")
	}
	if page.says("--directory must") {
		t.Error("the page was told about a flag")
	}
}

// Limits typed while the model list could not be read give way to the list.
func TestWebSetupDropsTypedLimitsOnceTheListIsRead(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", remoteTestKey)
	fake := fakeOpenRouter(t, initOpenRouterModels()...)
	models := fake.models
	fake.models = ""
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("openrouter")
	page.answer(3, map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier", "context-tokens": "9000", "output-tokens": "5000", "input-micro-usd-per-million-tokens": "90", "output-micro-usd-per-million-tokens": "91"})
	page.at(3)
	page.answer(2, nil)
	page.do("reload", nil)
	if page.question("context-tokens").Name == "" {
		t.Fatal("a list that still cannot be read dropped what was typed")
	}
	fake.models = models
	page.do("reload", nil)
	page.answer(5, nil)
	page.at(5)
	if limits, cost := page.row(page.state.Summary, "Limits").Value, page.row(page.state.Summary, "Cost").Value; limits != "context 128000 · output 16000 tokens" || !strings.HasPrefix(cost, "$3.30 in") {
		t.Fatalf("limits %q cost %q", limits, cost)
	}
}

// The state of a session is a snapshot: reading it while the checks run again
// is no race.
func TestWebSetupStateIsASnapshot(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", "")
	initFakeModelList(t, "gemma4:31b", "kimi-k3:1t")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("ollama-cloud")
	page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "kimi-k3:1t", "context-tokens": "128000", "output-tokens": "8192"})
	page.do("save", nil)
	if page.state.Saved == nil || page.state.Saved.Ready {
		t.Fatalf("saved %+v", page.state.Saved)
	}
	if key := page.row(page.state.Saved.Checks, "API key variable"); !strings.Contains(key.Value, "then check again") || len(key.Next) != 2 {
		t.Fatalf("key check %+v", key)
	}
	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", remoteTestKey)
	reading := make(chan struct{})
	go func() {
		defer close(reading)
		for range 200 {
			request, _ := http.NewRequest(http.MethodGet, page.address+"/api/setup", nil)
			request.Header.Set("Authorization", "Bearer "+page.token)
			if response, err := http.DefaultClient.Do(request); err == nil {
				_, _ = io.Copy(io.Discard, response.Body)
				response.Body.Close()
			}
		}
	}()
	for range 20 {
		page.do("reload", nil)
	}
	<-reading
	if !page.state.Saved.Ready {
		t.Fatalf("saved %+v", page.state.Saved)
	}
}

// A saved key that cannot be used is said, and does not stand in the way of
// another one.
func TestWebSetupReplacesAnUnusableKey(t *testing.T) {
	const variable = "OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD"
	t.Setenv(variable, "")
	initFakeModelList(t, "gemma4:31b", "kimi-k3:1t")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	saveTestKey(t, variable, remoteTestKey)
	store, _ := providerCredentialDirectory()
	if err := os.Chmod(filepath.Join(store, variable), 0o644); err != nil {
		t.Fatal(err)
	}
	page.begin()
	page.setupCommits("ollama-cloud")
	if page.state.Key.Unusable == "" || page.state.Key.Problem != "" || page.state.Key.Set != "" {
		t.Skipf("a key with broader permissions is usable here: %+v", page.state.Key)
	}
	page.do("key", map[string]any{"key": remoteTestKey})
	if page.state.Key.Problem != "" || page.state.Key.Entered != len(remoteTestKey) {
		t.Fatalf("key %+v", page.state.Key)
	}
	page.answer(2, nil)
	page.at(2)
}

// What is saved is the pair of commits that was confirmed.
func TestWebSetupSavesTheCommitsItShowed(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD", remoteTestKey)
	initFakeModelList(t, "gemma4:31b", "kimi-k3:1t")
	checkout := remoteBootstrapCheckout(t)
	checkoutGit(t, checkout, "update-ref", "refs/heads/main", "refs/heads/base")
	page := setupPageFor(t, checkout, systemSetupClock{})
	page.begin()
	page.answer(5, map[string]string{"provider": "ollama-cloud"})
	page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "kimi-k3:1t", "context-tokens": "128000", "output-tokens": "8192"})
	page.at(5)
	shown := page.row(page.state.Summary, "Review").Value
	addCommit(t, checkout)
	page.do("save", nil)
	if page.state.Phase != "steps" || page.state.Problem == nil || !strings.HasPrefix(page.state.Problem.Text, "The commits to compare changed") || setupExists(defaultSetupDirectory(page.checkout)) {
		t.Fatalf("phase %s problem %+v", page.state.Phase, page.state.Problem)
	}
	if now := page.row(page.state.Summary, "Review").Value; now == shown {
		t.Fatalf("the summary still shows %s", now)
	}
	if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
		t.Fatalf("saved %+v problem %+v", saved, page.state.Problem)
	}
}

// addCommit adds a commit to the checked out branch.
func addCommit(t *testing.T, checkout string) {
	t.Helper()
	identity := []string{"-c", "user.name=fixture", "-c", "user.email=fixture@invalid", "-c", "commit.gpgsign=false"}
	checkoutGit(t, checkout, append(identity, "read-tree", "refs/heads/base^{tree}")...)
	checkoutGit(t, checkout, append(identity, "commit", "--quiet", "--no-verify", "-m", "another change")...)
}

// A commit that lands after the summary, while the local models are looked at
// again before the setup is written, is not in it, from the page or from the
// terminal.
func TestSetupWritesTheCommitsThatWereConfirmed(t *testing.T) {
	// moving adds a commit at the first model check of bootstrap init.
	moving := func(t *testing.T, checkout string, armed *bool) {
		previous := ollamaReadTags
		t.Cleanup(func() { ollamaReadTags = previous })
		ollamaReadTags = func(context.Context, string) ([]ollamaTag, bool, error) {
			if *armed {
				*armed = false
				addCommit(t, checkout)
			}
			return nil, false, errOllamaTagsUnavailable
		}
	}
	check := func(t *testing.T, checkout, dir, confirmed string) {
		t.Helper()
		repo, err := loadRepositorySetup(t.Context(), checkout, dir)
		if err != nil {
			t.Fatal(err)
		}
		now, _, _ := initGit(t.Context(), checkout, "rev-parse", "HEAD")
		if index := slices.Index(repo.template, "--head"); now == confirmed || index < 0 || repo.template[index+1] != confirmed {
			t.Fatalf("confirmed %s, now %s, saved %v", confirmed, now, repo.template)
		}
	}
	t.Run("page", func(t *testing.T) {
		checkout, generation, verification, f := initLocalModelServers(t, false)
		page := setupPageFor(t, checkout, systemSetupClock{})
		armed := false
		moving(t, page.checkout, &armed)
		confirmed, _, _ := initGit(t.Context(), page.checkout, "rev-parse", "HEAD")
		page.begin()
		page.setupCommits("local")
		page.answer(2, map[string]string{"endpoint": generation})
		page.answer(2, map[string]string{"generation-model": f.generation.model})
		page.answer(2, map[string]string{"verification-endpoint": verification})
		page.answer(5, map[string]string{"verification-model": f.verification.model})
		page.at(5)
		armed = true
		if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
			t.Fatalf("saved %+v problem %+v", saved, page.state.Problem)
		}
		check(t, page.checkout, defaultSetupDirectory(page.checkout), confirmed)
	})
	t.Run("terminal", func(t *testing.T) {
		checkout, generation, verification, f := initLocalModelServers(t, false)
		page := setupPageFor(t, checkout, systemSetupClock{})
		armed := false
		moving(t, page.checkout, &armed)
		confirmed, _, _ := initGit(t.Context(), page.checkout, "rev-parse", "HEAD")
		// Without input the models are looked at once for each flag; the
		// summary comes after that.
		calls, read := 0, ollamaReadTags
		ollamaReadTags = func(ctx context.Context, endpoint string) ([]ollamaTag, bool, error) {
			calls++
			armed = calls == 3
			return read(ctx, endpoint)
		}
		runInitScriptAsIs(t, page.checkout, []string{"--no-input", "--base", "refs/heads/base", "--head", "HEAD", "--provider", "local", "--endpoint", generation, "--verification-endpoint", verification, "--generation-model", f.generation.model, "--verification-model", f.verification.model, "--context-tokens", "32768", "--output-tokens", "4096", "--declare-local-capabilities"})
		check(t, page.checkout, defaultSetupDirectory(page.checkout), confirmed)
	})
}

// Changing the provider of a saved setup looks only for the model servers on
// this machine before a pick.
func TestWebSetupChangeLooksOnlyOnThisMachineBeforeAPick(t *testing.T) {
	page := signinPage(t, func(*setupPage) {})
	if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
		t.Fatalf("saved %+v", saved)
	}
	tags, servers := 0, 0
	ollamaReadTags = func(context.Context, string) ([]ollamaTag, bool, error) {
		tags++
		return nil, false, errOllamaTagsUnavailable
	}
	initDetectLocalServers = func(context.Context) []initLocalServer {
		servers++
		return nil
	}
	page.begin()
	if servers != 0 {
		t.Fatal("the saved setup's settings looked for servers")
	}
	page.do("change", map[string]any{"setting": "route"})
	if tags != 0 || servers != 1 || page.state.Current != "ollama-cloud" || page.state.Provider != "" {
		t.Fatalf("%d tag reads, %d server looks, state %+v", tags, servers, page.state)
	}
	page.answer(1, map[string]string{"base": "base", "head": "review", "provider": ollamaSigninProvider})
	if tags == 0 {
		t.Fatal("the pick looked for no server")
	}
}

// The first step shows the model servers that answer on this machine before
// a pick, and sends no request off it. The providers are the wizard's menu.
func TestWebSetupShowsTheServersOfThisMachineFirst(t *testing.T) {
	fake := fakeOpenRouter(t, initOpenRouterModels()...)
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	initFakeLocalServers = []initLocalServer{{name: "Ollama", endpoint: "http://127.0.0.1:11434/v1", models: []modelcatalog.Model{{Selector: "qwen3:8b"}, {Selector: "gemma4:12b"}}}}
	t.Cleanup(func() { initFakeLocalServers = nil })
	page.begin()
	if page.state.Provider != "" || len(page.state.Servers) == 0 || page.state.Servers[0].Name != "Ollama" || page.state.Servers[0].Models != 2 || len(fake.requests) != 0 {
		t.Fatalf("provider %q, servers %+v, %d requests", page.state.Provider, page.state.Servers, len(fake.requests))
	}
	keys := []string{}
	for _, provider := range page.state.Providers {
		keys = append(keys, provider.Key)
	}
	if !slices.Equal(keys, []string{"openrouter", "ollama-cloud", "opencode-go", "local", chatGPTPlanProvider}) {
		t.Fatalf("providers %v", keys)
	}
	page.setupCommits("openrouter")
	if page.state.Servers[0].Models != 2 || len(fake.requests) != 0 {
		t.Fatalf("servers %+v, %d requests", page.state.Servers, len(fake.requests))
	}
}

// A saved copy is hashed once for each answer that names it.
func TestWebSetupHashesASavedCopyOnce(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENCODE_GO", remoteTestKey)
	initFakeModelList(t, "vendor/generator", "other/verifier")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("opencode-go")
	page.answer(5, map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier", "context-tokens": "128000", "output-tokens": "8192"})
	copied := filepath.Join(t.TempDir(), "account.pdf")
	if err := os.WriteFile(copied, []byte("account"), 0o600); err != nil {
		t.Fatal(err)
	}
	page.answer(5, map[string]string{"account-evidence-digest": copied})
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	page.answer(5, map[string]string{"valid-days": "9"})
	if got := page.question("account-evidence-digest"); got.Missing || got.Problem != "" {
		t.Fatalf("read again: %+v", got)
	}
	page.answer(5, map[string]string{"account-evidence-digest": t.TempDir()})
	page.answer(5, map[string]string{"account-evidence-digest": copied})
	if got := page.question("account-evidence-digest"); !strings.Contains(got.Problem, "Could not open") {
		t.Fatalf("a new answer was not read: %+v", got)
	}
}

// The identities of a local setup's plan and receipts depend on the folder
// itself.
var setupIdentity = regexp.MustCompile(`[0-9a-f]{64}`)

// A hash lasts as long as its answer: one that ends with the model or the
// provider is made again, also for the same path.
func TestWebSetupHashesAgainForANewAnswer(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENCODE_GO", remoteTestKey)
	initFakeModelList(t, "vendor/generator", "other/verifier", "third/model")
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("opencode-go")
	copied := filepath.Join(t.TempDir(), "terms.html")
	limits := map[string]string{"context-tokens": "128000", "output-tokens": "8192"}
	evidence := map[string]string{"verification-model-evidence-url": "https://evidence.fixture.invalid/terms", "verification-model-evidence-digest": copied, "account-evidence-url": "https://evidence.fixture.invalid/account", "account-evidence-digest": copied}
	answer := func(content string, models map[string]string) {
		t.Helper()
		if err := os.WriteFile(copied, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		page.answer(5, models)
		page.answer(5, limits)
		page.answer(5, evidence)
		page.at(5)
	}
	answer("first", map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier"})
	// Another checker ends its evidence; another provider ends all of it.
	answer("second", map[string]string{"verification-model": "third/model"})
	page.answer(1, map[string]string{"provider": "openrouter"})
	page.answer(1, map[string]string{"provider": "opencode-go"})
	answer("third", map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier"})
	answer("fourth", map[string]string{"verification-model": "third/model"})
	rest := map[string]string{"broker-evidence-url": "https://evidence.fixture.invalid/broker", "broker-evidence-digest": remoteTestDigest, "generation-model-evidence-url": "https://evidence.fixture.invalid/finder", "generation-model-evidence-digest": remoteTestDigest}
	page.answer(5, rest)
	if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
		t.Fatalf("saved %+v problem %+v questions %+v", saved, page.state.Problem, page.state.Questions)
	}
	// The account's answer is the third, and the checker's the fourth.
	recorded := strings.Join(decodedManifests(t, stringMustRead(t, filepath.Join(defaultSetupDirectory(page.checkout), "routes.json"))), "")
	for content, want := range map[string]bool{"first": false, "second": false, "third": true, "fourth": true} {
		if strings.Contains(recorded, initSHA256(content)) != want {
			t.Errorf("%s answer recorded: %v", content, !want)
		}
	}
}

// decodedManifests is the evidence of every route.
func decodedManifests(t *testing.T, routes string) []string {
	t.Helper()
	var inventory struct {
		Routes []struct {
			Manifest []byte `json:"evidence_manifest_base64"`
		} `json:"routes"`
	}
	if err := json.Unmarshal([]byte(routes), &inventory); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, route := range inventory.Routes {
		out = append(out, string(route.Manifest))
	}
	return out
}

// A checker's server without a list has none, not the finder's.
func TestWebSetupKeepsAnEmptyCheckerList(t *testing.T) {
	checkout, generation, verification, f := initLocalModelServers(t, false)
	page := setupPageFor(t, checkout, systemSetupClock{})
	previous := initListModels
	t.Cleanup(func() { initListModels = previous })
	initListModels = func(ctx context.Context, source modelcatalog.Source, allowRemote bool, resolver modelcatalog.CredentialResolver) ([]modelcatalog.Model, error) {
		if strings.HasPrefix(source.URL, verification) {
			return nil, io.ErrUnexpectedEOF
		}
		return previous(ctx, source, allowRemote, resolver)
	}
	page.begin()
	page.setupCommits("local")
	page.answer(2, map[string]string{"endpoint": generation})
	page.answer(2, map[string]string{"generation-model": f.generation.model})
	page.answer(2, map[string]string{"verification-endpoint": verification})
	if len(page.state.Finder) != 1 || page.state.SameModels || len(page.state.Checker) != 0 {
		t.Fatalf("finder %+v same %v checker %+v", page.state.Finder, page.state.SameModels, page.state.Checker)
	}
	// Looking again, from any step, keeps what was typed for the server.
	page.answer(3, map[string]string{"verification-model": f.verification.model, "context-tokens": "16000", "output-tokens": "5000", "local-key": "no"})
	page.at(3)
	for _, step := range []int{1, 2} {
		page.answer(step, nil)
		page.do("reload", nil)
	}
	page.answer(5, nil)
	page.at(5)
	if limits := page.row(page.state.Summary, "Limits").Value; limits != "context 16000 · output 5000 tokens" {
		t.Fatalf("limits %q", limits)
	}
	initListModels = previous
	page.answer(1, nil)
	page.do("reload", nil)
	page.answer(5, nil)
	page.at(5)
	if limits := page.row(page.state.Summary, "Limits").Value; limits != "context 16000 · output 5000 tokens" {
		t.Fatalf("limits after the list was read %q", limits)
	}
}

// What was typed without OpenRouter's lists goes only once they are read, also
// when they were asked for again from an earlier step.
func TestWebSetupDropsTypedLimitsFromAnEarlierStep(t *testing.T) {
	t.Setenv("OPEN_TRESTLE_PROVIDER_OPENROUTER", remoteTestKey)
	fake := fakeOpenRouter(t, initOpenRouterModels()...)
	models := fake.models
	fake.models = ""
	page := setupPageFor(t, remoteBootstrapCheckout(t), systemSetupClock{})
	page.begin()
	page.setupCommits("openrouter")
	page.answer(3, map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier", "context-tokens": "9000", "output-tokens": "5000", "input-micro-usd-per-million-tokens": "90", "output-micro-usd-per-million-tokens": "91"})
	page.at(3)
	page.answer(1, nil)
	page.do("reload", nil)
	page.answer(3, nil)
	page.at(3)
	if page.question("context-tokens").Value != "9000" {
		t.Fatal("a list that still cannot be read dropped what was typed")
	}
	page.answer(1, nil)
	page.do("reload", nil)
	fake.models = models
	page.answer(5, nil)
	page.at(5)
	if limits := page.row(page.state.Summary, "Limits").Value; limits != "context 128000 · output 16000 tokens" {
		t.Fatalf("limits %q", limits)
	}
}

// folderFiles is every file of a setup folder, with the folder's own name and
// the home folder replaced.
func folderFiles(t *testing.T, home, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, _ := filepath.Rel(dir, path)
		name = filepath.ToSlash(name)
		content := strings.ReplaceAll(strings.ReplaceAll(stringMustRead(t, path), dir, "FOLDER"), home, "HOME")
		if strings.HasPrefix(name, "runs/") {
			name, content = setupIdentity.ReplaceAllString(name, "IDENTITY"), setupIdentity.ReplaceAllString(content, "IDENTITY")
		}
		files[name] = content
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// For every provider the page saves the folder that the wizard saves.
func TestWebSetupFoldersAreTheWizards(t *testing.T) {
	// checks.json is the answer that only the page asks before a review.
	unshared := []string{"checks.json"}
	for provider, test := range map[string]struct {
		key   string
		flags []string
		steps func(page *setupPage, now time.Time)
	}{
		"ollama-cloud": {
			key:   "OPEN_TRESTLE_PROVIDER_OLLAMA_CLOUD",
			flags: []string{"--generation-model", "gemma4:31b", "--verification-model", "kimi-k3:1t", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "500000", "--output-micro-usd-per-million-tokens", "2000000", "--spending-limit", "20", "--declare-remote-route"},
			steps: func(page *setupPage, _ time.Time) {
				page.answer(5, map[string]string{"generation-model": "gemma4:31b", "verification-model": "kimi-k3:1t", "context-tokens": "128000", "output-tokens": "8192", "per-token": "yes", "input-micro-usd-per-million-tokens": "0.5", "output-micro-usd-per-million-tokens": "2"})
			},
		},
		"opencode-go": {
			key:   "OPEN_TRESTLE_PROVIDER_OPENCODE_GO",
			flags: []string{"--generation-model", "vendor/generator", "--verification-model", "other/verifier", "--context-tokens", "128000", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--declare-remote-route", "--declare-opencode-go-account"},
			steps: func(page *setupPage, _ time.Time) {
				answers := map[string]string{"generation-model": "vendor/generator", "verification-model": "other/verifier", "context-tokens": "128000", "output-tokens": "8192"}
				for _, item := range []string{"broker", "account", "generation-model", "verification-model"} {
					answers[item+"-evidence-url"], answers[item+"-evidence-digest"] = "https://evidence.fixture.invalid/"+item, remoteTestDigest
				}
				page.answer(5, answers)
			},
		},
		ollamaSigninProvider: {
			flags: []string{"--generation-model", "gpt-oss:120b-cloud", "--verification-model", "qwen3-coder:480b-cloud", "--context-tokens", "131072", "--output-tokens", "8192", "--input-micro-usd-per-million-tokens", "0", "--output-micro-usd-per-million-tokens", "0", "--max-cost-micro-usd", "0", "--declare-remote-route", "--declare-ollama-cloud-signin"},
			steps: func(page *setupPage, _ time.Time) {
				page.answer(5, map[string]string{"generation-model": "gpt-oss:120b-cloud", "verification-model": "qwen3-coder:480b-cloud", "context-tokens": "131072", "output-tokens": "8192"})
			},
		},
	} {
		t.Run(provider, func(t *testing.T) {
			if test.key != "" {
				t.Setenv(test.key, remoteTestKey)
			}
			t.Setenv("USER", "fixture-user")
			initFakeModelList(t, "gemma4:31b", "kimi-k3:1t", "vendor/generator", "other/verifier")
			previous := ollamaReadTags
			t.Cleanup(func() { ollamaReadTags = previous })
			ollamaReadTags = func(context.Context, string) ([]ollamaTag, bool, error) {
				tags := []ollamaTag{}
				for _, name := range []string{"gpt-oss:120b-cloud", "qwen3-coder:480b-cloud"} {
					tags = append(tags, ollamaTag{Name: name, Model: name, RemoteHost: ollamaCloudRemoteHost, ContextLength: 131072})
				}
				return tags, provider == ollamaSigninProvider, nil
			}
			now := time.Now().UTC().Truncate(time.Second)
			page := setupPageFor(t, remoteBootstrapCheckout(t), setupClockAt{now})
			flags := append([]string{"--no-input", "--base", "refs/heads/base", "--head", "refs/heads/review", "--provider", provider}, test.flags...)
			if provider == "opencode-go" {
				at := now.Format(time.RFC3339)
				flags = append(flags, "--evidence-retrieved-at", at, "--reviewed-at", at, "--valid-from", at, "--valid-until", now.AddDate(0, 0, 30).Format(time.RFC3339))
				for _, item := range []string{"broker", "account", "generation-model", "verification-model"} {
					flags = append(flags, "--"+item+"-evidence", "https://evidence.fixture.invalid/"+item+","+remoteTestDigest)
				}
			}
			wizard := terminalFolder(t, page, flags, setupClockAt{now})
			page.begin()
			page.setupCommits("ollama-cloud")
			page.answer(1, map[string]string{"provider": provider})
			test.steps(page, now)
			page.at(5)
			if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
				t.Fatalf("saved %+v problem %+v", saved, page.state.Problem)
			}
			compareFolders(t, folderFiles(t, page.home, defaultSetupDirectory(page.checkout)), wizard, unshared)
		})
	}
	t.Run("local", func(t *testing.T) {
		t.Setenv("USER", "fixture-user")
		checkout, generation, verification, f := initLocalModelServers(t, false)
		now := time.Now().UTC().Truncate(time.Second)
		page := setupPageFor(t, checkout, setupClockAt{now})
		wizard := terminalFolder(t, page, []string{"--no-input", "--base", "refs/heads/base", "--head", "refs/heads/review", "--provider", "local", "--endpoint", generation, "--verification-endpoint", verification, "--generation-model", f.generation.model, "--verification-model", f.verification.model, "--context-tokens", "32768", "--output-tokens", "4096", "--declare-local-capabilities"}, setupClockAt{now})
		page.begin()
		page.setupCommits("local")
		page.answer(2, map[string]string{"endpoint": generation})
		page.answer(2, map[string]string{"generation-model": f.generation.model})
		page.answer(2, map[string]string{"verification-endpoint": verification})
		page.answer(5, map[string]string{"verification-model": f.verification.model})
		page.at(5)
		if saved := page.do("save", nil).Saved; saved == nil || !saved.Ready {
			t.Fatalf("saved %+v problem %+v", saved, page.state.Problem)
		}
		compareFolders(t, folderFiles(t, page.home, defaultSetupDirectory(page.checkout)), wizard, unshared)
	})
}

// terminalFolder saves a setup with the wizard in a home folder of its own.
func terminalFolder(t *testing.T, page *setupPage, flags []string, clock setupClock) map[string]string {
	t.Helper()
	home, state := t.TempDir(), os.Getenv("XDG_STATE_HOME")
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	if code := runInitWithClock(t.Context(), flags, strings.NewReader(""), &stdout, &stderr, clock); code != initExitDone {
		t.Fatalf("init exit=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	files := folderFiles(t, home, defaultSetupDirectory(page.checkout))
	t.Setenv("HOME", page.home)
	t.Setenv("XDG_STATE_HOME", state)
	return files
}

func compareFolders(t *testing.T, page, wizard map[string]string, unshared []string) {
	t.Helper()
	compared := 0
	for name, content := range wizard {
		if slices.Contains(unshared, name) {
			continue
		}
		compared++
		if page[name] != content {
			t.Errorf("%s differs from the wizard's:\n%s\nwant\n%s", name, page[name], content)
		}
	}
	for name := range page {
		if _, found := wizard[name]; !found && !slices.Contains(unshared, name) {
			t.Errorf("the wizard writes no %s", name)
		}
	}
	if compared < 4 {
		t.Fatalf("only %d files were compared", compared)
	}
}
