package reviewapp

// Setup is a setup session as a front end shows it: the steps of `trestle
// init` as a form. A key's text is never in it.
type Setup struct {
	// Session names the session, and Revision counts its changes. A request
	// names both, so one from an older form or for an ended session is
	// refused. The server sets them.
	Session  string `json:"session"`
	Revision int    `json:"revision"`
	// Phase is "choose" for a repository with a saved setup, "steps" while
	// the steps are answered, "saved" once the setup is, and "blocked" when
	// there is nothing to set up; Problem then says why.
	Phase string `json:"phase"`
	// Busy is set while a request is at work.
	Busy       bool   `json:"busy,omitempty"`
	Step       int    `json:"step"`
	Repository string `json:"repository"`
	Folder     string `json:"folder,omitempty"`
	// Problem is what stops Step, apart from its questions.
	Problem *SetupProblem `json:"problem,omitempty"`
	// Notice is the outcome of a change to a saved setup.
	Notice  *SetupNote    `json:"notice,omitempty"`
	Changes []SetupChange `json:"changes,omitempty"`
	Scanner *SetupProblem `json:"scanner,omitempty"`

	Providers []SetupProvider `json:"providers,omitempty"`
	Provider  string          `json:"provider,omitempty"`
	// Current is the provider of the saved setup.
	Current string `json:"current,omitempty"`
	// Routes are the ways to reach the provider, when it has several, and
	// Route the one chosen.
	Routes []SetupChoice `json:"routes,omitempty"`
	Route  string        `json:"route,omitempty"`
	// Hint is what to do for a route that is not offered.
	Hint *SetupProblem `json:"hint,omitempty"`
	// Destination says where a review sends the source.
	Destination string        `json:"destination,omitempty"`
	Servers     []SetupServer `json:"servers,omitempty"`
	Key         *SetupKey     `json:"key,omitempty"`

	Questions []SetupQuestion `json:"questions,omitempty"`
	Notes     []SetupNote     `json:"notes,omitempty"`
	// Finder and Checker are the models offered for each role. With SameModels
	// the checker's are the finder's, and Checker is left out. Rule is what the
	// checker must be.
	Finder  []SetupModel `json:"finder,omitempty"`
	Checker []SetupModel `json:"checker,omitempty"`
	// SameModels is not an empty Checker: that role then has no list.
	SameModels bool   `json:"same_models,omitempty"`
	Rule       string `json:"rule,omitempty"`
	// FinderFacts and CheckerFacts are what the provider reports about the
	// chosen models.
	FinderFacts  []string `json:"finder_facts,omitempty"`
	CheckerFacts []string `json:"checker_facts,omitempty"`
	// Signin is the sign-in check of a setup through Ollama on this machine,
	// once both models are chosen.
	Signin *SetupSignin `json:"signin,omitempty"`
	// ChatGPT is the ChatGPT sign-in of a setup on a ChatGPT plan.
	ChatGPT *SetupChatGPT `json:"chatgpt,omitempty"`
	// Spending says what a spending limit does, or why there is none to set.
	Spending *SetupSpending `json:"spending,omitempty"`
	// Sandbox says why this machine cannot run the repository checks.
	Sandbox      string             `json:"sandbox,omitempty"`
	Summary      []Row              `json:"summary,omitempty"`
	Declarations []SetupDeclaration `json:"declarations,omitempty"`
	// Probe offers test requests to the models of a local setup.
	Probe string      `json:"probe,omitempty"`
	Saved *SetupSaved `json:"saved,omitempty"`
}

// SetupProblem is something wrong, with the commands that fix it. Again is
// set when checking again may clear it.
type SetupProblem struct {
	Text     string   `json:"text"`
	Commands []string `json:"commands,omitempty"`
	Again    bool     `json:"again,omitempty"`
}

// SetupNote is a line of a step.
type SetupNote struct {
	Step    int    `json:"step,omitempty"`
	Text    string `json:"text"`
	Warning bool   `json:"warning,omitempty"`
}

// SetupChange is a setting of a saved setup that can be changed.
type SetupChange struct {
	Setting string `json:"setting"`
	Label   string `json:"label"`
	Value   string `json:"value"`
	// Question and Proposed are what the change asks, if anything.
	Question string `json:"question,omitempty"`
	Proposed string `json:"proposed,omitempty"`
}

// SetupProvider is a place where the models can run.
type SetupProvider struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	About  string `json:"about"`
	Detail string `json:"detail"`
}

// SetupChoice is one option of a choice.
type SetupChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// SetupServer is a model server on this machine. Models counts the models it
// lists, and is 0 for one that does not answer.
type SetupServer struct {
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Models   int    `json:"models"`
}

// SetupKey is the API key of the provider: its variable and where it is, never
// the key. Set is a key found in the environment or the credential store, and
// Entered the length of one typed in this session, which is saved at the end.
// Ending is its last four characters when it is long enough to show them.
type SetupKey struct {
	Variable string `json:"variable"`
	Provider string `json:"provider"`
	Set      string `json:"set,omitempty"`
	Entered  int    `json:"entered,omitempty"`
	Ending   string `json:"ending,omitempty"`
	// Checked says what the provider said about the entered key.
	Checked string `json:"checked,omitempty"`
	Warning bool   `json:"warning,omitempty"`
	// Problem says why the last key typed was not taken, and Unusable why a
	// saved one cannot be used.
	Problem  string `json:"problem,omitempty"`
	Unusable string `json:"unusable,omitempty"`
	// Saves says where an entered key is saved, and Later the command that
	// saves it another time.
	Saves string `json:"saves"`
	Later string `json:"later"`
}

// SetupQuestion is a field of a step. Kind is "text", "yesno", or "evidence"
// for an address whose public page can be fetched.
type SetupQuestion struct {
	Step  int    `json:"step"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Group string `json:"group,omitempty"`
	Label string `json:"label"`
	Value string `json:"value"`
	// Proposed is the answer the wizard proposes.
	Proposed string `json:"proposed,omitempty"`
	// Missing is a question the step cannot go on without, and Problem what
	// is wrong with its answer.
	Missing bool   `json:"missing,omitempty"`
	Problem string `json:"problem,omitempty"`
	// Fetched is the SHA-256 of the page fetched for the address, FetchedFrom
	// the address it was read from after any redirect, and FetchedBytes its
	// size. The operator confirms them.
	Fetched      string `json:"fetched,omitempty"`
	FetchedFrom  string `json:"fetched_from,omitempty"`
	FetchedBytes int64  `json:"fetched_bytes,omitempty"`
}

// SetupModel is a model a provider lists, with its family when it is known,
// the most it charges and the notes the list gives.
type SetupModel struct {
	ID     string   `json:"id"`
	Family string   `json:"family,omitempty"`
	Price  string   `json:"price,omitempty"`
	Notes  []string `json:"notes,omitempty"`
}

// SetupSignin says what the sign-in check sends, and how the last check of
// the chosen finder model went: Result is empty before one, OK is set when it
// passed, and Commands fix what it found.
type SetupSignin struct {
	About    string   `json:"about"`
	Result   string   `json:"result,omitempty"`
	OK       bool     `json:"ok,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

// SetupChatGPT is the ChatGPT sign-in of a setup on a ChatGPT plan. It names
// accounts by their tag and holds no token, code, state or client ID.
type SetupChatGPT struct {
	// Status is "signed-out", "pending", "signed-in", "failed", "canceled" or
	// "timed-out".
	Status string `json:"status"`
	// Open is the one-time address on this machine that leads to OpenAI's
	// sign-in page while Status is "pending".
	Open string `json:"open,omitempty"`
	// Account is the tag of the account the setup uses.
	Account string `json:"account,omitempty"`
	// Accounts are the other accounts saved on this machine.
	Accounts []SetupChatGPTAccount `json:"accounts,omitempty"`
	// Message says how the last sign-in or sign-out went.
	Message string `json:"message,omitempty"`
	// Usage is the page where the plan's usage is managed.
	Usage string `json:"usage"`
}

// SetupChatGPTAccount is a ChatGPT account saved on this machine. Ready is
// one signed in with plan usage allowed.
type SetupChatGPTAccount struct {
	Tag   string `json:"tag"`
	Ready bool   `json:"ready,omitempty"`
}

// SetupSpending is the spending limit step. Unset says why there is no limit
// to set here.
type SetupSpending struct {
	About string `json:"about"`
	Unset string `json:"unset,omitempty"`
}

// SetupDeclaration is what the operator states by saving.
type SetupDeclaration struct {
	Title string   `json:"title"`
	Facts []string `json:"facts"`
	Doc   string   `json:"doc"`
}

// SetupSaved is how saving went: what was saved and the setup checks. Ready
// is a setup that can review now.
type SetupSaved struct {
	Ready   bool   `json:"ready"`
	Folder  string `json:"folder"`
	Summary string `json:"summary"`
	Rows    []Row  `json:"rows"`
	Checks  []Row  `json:"checks"`
}

// SetupSession is one setup in progress. Its methods are called one at a
// time. An error is a request the session cannot take as it stands; everything
// the operator has to see is in the state.
type SetupSession interface {
	State() Setup
	// Answer takes answers by question name, "" to take one back, and goes to
	// step, or to the first step before it that is not complete.
	Answer(step int, answers map[string]string) error
	// EnterKey takes a key: for the end of the steps, or to replace the key
	// of a saved setup at once.
	EnterKey(key string) error
	// Change changes a setting of a saved setup, or starts its steps.
	Change(setting, value string) error
	// Fetch reads the public page of an evidence question.
	Fetch(question string) error
	// Reload looks again at what could not be read.
	Reload() error
	// CheckSignin sends the sign-in check's test message, which the operator
	// asked for.
	CheckSignin() error
	// ChatGPT acts on the ChatGPT sign-in of a setup on a ChatGPT plan:
	// "start" signs in in the browser, again as the account tag names or as
	// a new account without one; "use" uses the signed-in account tag names;
	// "status" reads how a sign-in under way stands; "cancel" stops it; and
	// "sign-out" signs out the account the setup uses.
	ChatGPT(action, tag string) error
	// Save saves the setup the state shows, which the operator confirmed.
	Save(probe bool) error
	// Close forgets the session and its key.
	Close()
}
