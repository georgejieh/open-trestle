package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/adapters/providers/chatgpt"
	"github.com/georgejieh/open-trestle/internal/credentialstore"
	"github.com/georgejieh/open-trestle/spending"
)

// `trestle keys` manages the provider API keys Open Trestle can find:
//
//	trestle keys                 (or keys list) each key variable and where its key comes from
//	trestle keys set VAR         type the key with hidden input (or pipe it in) and save it
//	trestle keys remove VAR      delete the saved key
//	trestle keys sign-out chatgpt [ACCOUNT]   sign out of ChatGPT and revoke the sign-in
//
// A key is found in the environment first, then in the credential store.
// Nothing here prints a key: list shows the variable name, where the key
// comes from and at most its last four characters. The ChatGPT sign-in
// is listed by its email and state, never a token.

func writeKeysUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle keys [list]   (each API key variable and where its key comes from)")
	fmt.Fprintln(w, "       trestle keys set OPEN_TRESTLE_PROVIDER_NAME      (type the key, hidden, or pipe it in; it is checked and saved)")
	fmt.Fprintln(w, "       trestle keys remove OPEN_TRESTLE_PROVIDER_NAME   (delete the saved key)")
	fmt.Fprintln(w, "       trestle keys sign-out chatgpt [ACCOUNT]          (sign out of ChatGPT on this machine and revoke the sign-in)")
}

func keysFail(stderr io.Writer, code int, format string, values ...any) int {
	return commandFail(stderr, code, "keys", fmt.Sprintf(format, values...))
}

func runKeys(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		writeKeysUsage(stdout)
		return 0
	}
	if len(args) == 0 || len(args) == 1 && args[0] == "list" {
		return runKeysList(ctx, stdout, stderr)
	}
	if len(args) >= 2 && len(args) <= 3 && args[0] == "sign-out" && args[1] == "chatgpt" {
		email := ""
		if len(args) == 3 {
			email = args[2]
		}
		return runKeysSignOutChatGPT(ctx, email, stdout, stderr)
	}
	if len(args) != 2 || args[0] != "set" && args[0] != "remove" {
		writeKeysUsage(stderr)
		return 2
	}
	name := args[1]
	if !credentialstore.ValidName(name) {
		example := "trestle keys " + args[0] + " OPEN_TRESTLE_PROVIDER_NAME"
		if _, err := initCredentialName(name); err != nil {
			return commandFail(stderr, 2, "keys", err.Error()+" Nothing was changed.", example)
		}
		return commandFail(stderr, 2, "keys", name+" is not an OPEN_TRESTLE_PROVIDER_ variable name. Nothing was changed.", example)
	}
	if args[0] == "remove" {
		return runKeysRemove(ctx, name, stdout, stderr)
	}
	return runKeysSet(ctx, name, stdin, stdout, stderr)
}

// keysMaskedSuffix shows the last four characters of a long key, so two keys
// can be told apart; a short key shows nothing.
func keysMaskedSuffix(key string) string {
	if len(key) < 24 {
		return ""
	}
	return "ends in …" + key[len(key)-4:]
}

// keysKnownNames are the variables worth listing: every saved key, every
// OPEN_TRESTLE_PROVIDER_ variable set in this shell, and the variables this
// repository's setup names.
func keysKnownNames(ctx context.Context, store *credentialstore.Store) ([]string, error) {
	names := []string{}
	saved, err := store.Names()
	names = append(names, saved...)
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok && value != "" && credentialstore.ValidName(name) {
			names = append(names, name)
		}
	}
	if setup, ok := currentRepositorySetup(ctx); ok {
		names = append(names, setup.credentials...)
	}
	slices.Sort(names)
	return slices.Compact(names), err
}

func runKeysList(ctx context.Context, stdout, stderr io.Writer) int {
	store, err := providerCredentialStore()
	if err != nil {
		return keysFail(stderr, 1, "the credential folder cannot be found (set HOME or XDG_CONFIG_HOME)")
	}
	names, listErr := keysKnownNames(ctx, store)
	p := newOutPrinter(ctx, stdout)
	if p.terminal {
		keysListTerminal(p, store, names, listErr)
		keysListChatGPT(ctx, p, stdout)
		return 0
	}
	fmt.Fprintf(stdout, "API keys (the environment first, then the keys saved in %s):\n", providerCredentialDisplayDirectory())
	if listErr != nil {
		fmt.Fprintf(stdout, "  The saved keys cannot be read: %v\n", listErr)
	}
	if len(names) == 0 {
		fmt.Fprintln(stdout, "  No API key is set or saved.")
		fmt.Fprintln(stdout, "  Save one: trestle keys set OPEN_TRESTLE_PROVIDER_NAME   (for example OPEN_TRESTLE_PROVIDER_OPENROUTER)")
		keysListChatGPT(ctx, p, stdout)
		return 0
	}
	width := 0
	for _, name := range names {
		width = max(width, len(name))
	}
	for _, name := range names {
		key, state := providerKey(name)
		where := state.where()
		if keysBothSet(store, name, state) {
			where += "; a saved key exists too, and the environment wins"
		}
		if suffix := keysMaskedSuffix(key); suffix != "" {
			where += " · " + suffix
		}
		fmt.Fprintf(stdout, "  %-*s  %s\n", width, name, where)
	}
	fmt.Fprintln(stdout, "Change one: trestle keys set NAME · delete a saved one: trestle keys remove NAME")
	keysListChatGPT(ctx, p, stdout)
	return 0
}

// keysListTerminal is the key list for a person: each variable on its own row
// whose mark says whether a key is found, its state indented beneath, then
// the commands that change one.
func keysListTerminal(p outPrinter, store *credentialstore.Store, names []string, listErr error) {
	p.heading("API keys")
	p.hint("  The environment first, then the keys saved in " + providerCredentialDisplayDirectory() + ".")
	if listErr != nil {
		p.rows(outRow{mark: p.bad, value: fmt.Sprintf("The saved keys cannot be read: %v", listErr)})
	}
	if len(names) == 0 {
		p.rows(outRow{mark: p.optional, value: "No API key is set or saved."})
		p.next("trestle keys set OPEN_TRESTLE_PROVIDER_NAME   (for example OPEN_TRESTLE_PROVIDER_OPENROUTER)")
		return
	}
	for _, name := range names {
		key, state := providerKey(name)
		mark, where := p.ok, state.where()
		switch {
		case state.source == providerKeyFromStore:
			where = "saved"
		case !state.available():
			mark = p.bad
		}
		if keysBothSet(store, name, state) {
			where += "; a saved key too, and the environment wins"
		}
		if suffix := keysMaskedSuffix(key); suffix != "" {
			where += " · " + suffix
		}
		p.rows(outRow{mark: mark, value: name})
		p.detail(where, initToneBody)
	}
	p.next("trestle keys set NAME", "trestle keys remove NAME")
}

// keysBothSet reports a key in the environment that is saved too.
func keysBothSet(store *credentialstore.Store, name string, state providerKeyState) bool {
	if state.source != providerKeyFromEnvironment {
		return false
	}
	_, saved, err := store.Get(name)
	return err == nil && saved
}

// readKeyInput reads the key: with hidden input on a terminal, or one line
// from a pipe. It returns "" for an empty answer.
func readKeyInput(ctx context.Context, name string, stdin io.Reader, stdout, stderr io.Writer) (string, error) {
	if terminal, ok := openEchoTerminal(stdin); ok {
		style := newInitStyle(stdout, false)
		prompt := newInitPrompter(ctx, stdin, stdout, style, func(line string) {
			for _, part := range initFit(line, initWidth) {
				fmt.Fprintln(stdout, part)
			}
		})
		defer prompt.close()
		fmt.Fprintf(stdout, "  Paste the key for %s. It stays hidden while you type; afterwards only its length and last four characters are shown.\n", name)
		return prompt.askSecret("API key for "+name, terminal)
	}
	line, err := readInitLine(bufio.NewReaderSize(stdin, initMaxAnswerBytes))
	if err != nil {
		return "", nil
	}
	if line == "\x00too-long" {
		return "", credentialstore.ErrInvalidKey
	}
	return line, nil
}

func runKeysSet(ctx context.Context, name string, stdin io.Reader, stdout, stderr io.Writer) int {
	store, err := providerCredentialStore()
	if err != nil {
		return keysFail(stderr, 1, "the credential folder cannot be found (set HOME or XDG_CONFIG_HOME). Nothing was changed.")
	}
	again := "trestle keys set " + name
	key, err := readKeyInput(ctx, name, stdin, stdout, stderr)
	switch {
	case errors.Is(err, errInitSecretUnavailable):
		return commandFail(stderr, 1, "keys", "hidden input is not available on this terminal, so no key was read. Nothing was changed. Pipe the key in instead:", "read -rs KEY && printf '%s\\n' \"$KEY\" | "+again)
	case errors.Is(err, errInitInputEnded) || errors.Is(err, errInitTooManyTries):
		return commandFail(stderr, 2, "keys", "no key was read. Nothing was changed.", again)
	case err != nil || key != "" && credentialstore.ValidKey(key) != nil:
		return commandFail(stderr, 2, "keys", "that is not a usable API key: it must be one line of printable characters without spaces. Nothing was changed.", again)
	case key == "":
		return commandFail(stderr, 2, "keys", "no key was given. Nothing was changed.", again)
	}
	p := newOutPrinter(ctx, stdout)
	if usageUsualProviders()[name] == "openrouter" {
		_, err := spending.ReadOpenRouterKeyUsage(ctx, usageOpenRouterTransport, key)
		var status spending.OpenRouterKeyStatusError
		switch {
		case err == nil:
			p.note(p.ok, "OpenRouter accepted the key (one GET /api/v1/key, which costs nothing and sends no source).")
		case errors.As(err, &status) && status.KeyRefused():
			return commandFail(stderr, 4, "keys", fmt.Sprintf("OpenRouter refused this key (HTTP %d); nothing was saved. Check that you copied the whole key and try again:", status.StatusCode), again)
		default:
			p.note(p.wait, fmt.Sprintf("The key could not be checked (%s); it is saved as typed, and the next review shows whether it works.", strings.TrimPrefix(err.Error(), spending.ErrOpenRouterKeyUnreadable.Error()+": ")))
		}
	} else {
		p.note(p.optional, "This provider has no call that checks a key for free, so the key is not checked now; the next review shows whether it works.")
	}
	if err := store.Set(ctx, name, key); err != nil {
		return keysFail(stderr, 1, "the key could not be saved (%v). Nothing was changed.", err)
	}
	p.note(p.ok, fmt.Sprintf("Saved the key for %s in %s (%s).", name, providerCredentialDisplayDirectory(), providerCredentialProtection()))
	if os.Getenv(name) != "" {
		p.note(p.wait, fmt.Sprintf("Note: %s is also set in this shell, and the environment wins over the saved key until you unset it.", name))
	}
	return 0
}

func runKeysRemove(ctx context.Context, name string, stdout, stderr io.Writer) int {
	store, err := providerCredentialStore()
	if err != nil {
		return keysFail(stderr, 1, "the credential folder cannot be found (set HOME or XDG_CONFIG_HOME). Nothing was changed.")
	}
	removed, err := store.Remove(ctx, name)
	if err != nil {
		return commandFail(stderr, 1, "keys", fmt.Sprintf("the saved key could not be removed (%v). See what is saved:", err), "trestle keys")
	}
	p := newOutPrinter(ctx, stdout)
	if removed {
		p.note(p.ok, "Removed the saved key for "+name+".")
	} else {
		p.note(p.optional, "No key is saved for "+name+"; nothing was changed.")
	}
	if os.Getenv(name) != "" {
		p.note(p.wait, name+" is still set in this shell; reviews from this shell keep using it.")
	}
	return 0
}

// chatGPTDisplayDirectory is the ChatGPT sign-in folder as shown on screen.
func chatGPTDisplayDirectory() string {
	dir, err := chatGPTDirectory()
	if err != nil {
		return "~/.config/open-trestle/chatgpt"
	}
	return initDisplayPath(dir)
}

// chatGPTAccountState says whether an account is signed in and may use its
// ChatGPT plan.
func chatGPTAccountState(account chatgpt.Account) string {
	switch {
	case !account.SignedIn:
		return "signed out; to sign in again, run `trestle init` in a repository set up with this account and choose " + chatGPTSignInAgainLabel
	case !account.PlanUsage:
		return "signed in, but the sign-in does not allow ChatGPT plan usage; run `trestle init` in a repository set up with this account, choose " + chatGPTSignInAgainLabel + " and allow it"
	}
	return "signed in · ChatGPT plan usage allowed"
}

// keysListChatGPT lists the saved ChatGPT accounts after the keys, or nothing
// when there are none.
func keysListChatGPT(ctx context.Context, p outPrinter, stdout io.Writer) {
	var accounts []chatgpt.Account
	client, err := newChatGPTClient()
	if err == nil {
		accounts, err = client.Accounts(ctx)
	}
	if err == nil && len(accounts) == 0 {
		return
	}
	// Signing out is offered only when an account is signed in.
	signedIn := slices.ContainsFunc(accounts, func(account chatgpt.Account) bool { return account.SignedIn })
	if !p.terminal {
		fmt.Fprintf(stdout, "ChatGPT sign-in (saved in %s):\n", chatGPTDisplayDirectory())
		if err != nil {
			fmt.Fprintf(stdout, "  The ChatGPT sign-in cannot be read: %s\n", chatGPTSignInProblem(err))
			return
		}
		for _, account := range accounts {
			fmt.Fprintf(stdout, "  %s  %s\n", chatGPTAccountName(account), chatGPTAccountState(account))
		}
		if signedIn {
			fmt.Fprintln(stdout, "Sign out: trestle keys sign-out chatgpt · sign in again: trestle init")
		} else {
			fmt.Fprintln(stdout, "Sign in again: trestle init")
		}
		return
	}
	p.heading("ChatGPT sign-in")
	p.hint("  Saved in " + chatGPTDisplayDirectory() + ".")
	if err != nil {
		p.rows(outRow{mark: p.bad, value: "The ChatGPT sign-in cannot be read: " + chatGPTSignInProblem(err)})
		return
	}
	for _, account := range accounts {
		mark := p.ok
		if !account.SignedIn || !account.PlanUsage {
			mark = p.bad
		}
		p.rows(outRow{mark: mark, value: chatGPTAccountName(account)})
		p.detail(chatGPTAccountState(account), initToneBody)
	}
	if signedIn {
		p.next("trestle keys sign-out chatgpt", "trestle init")
	} else {
		p.next("trestle init")
	}
}

// runKeysSignOutChatGPT signs out the signed-in ChatGPT account, or the one
// whose account tag or email is email: it revokes the sign-in at OpenAI and deletes its
// tokens on this machine.
func runKeysSignOutChatGPT(ctx context.Context, email string, stdout, stderr io.Writer) int {
	client, err := newChatGPTClient()
	if err != nil {
		return keysFail(stderr, 1, "the ChatGPT sign-in folder cannot be found (set HOME or XDG_CONFIG_HOME). Nothing was changed.")
	}
	accounts, err := client.Accounts(ctx)
	if err != nil {
		return keysFail(stderr, 1, "the ChatGPT sign-in cannot be read (%s). Nothing was changed.", chatGPTSignInProblem(err))
	}
	var chosen []chatgpt.Account
	for _, account := range accounts {
		if account.SignedIn && (email == "" || email == chatGPTAccountTag(account) || strings.EqualFold(account.Email, email)) {
			chosen = append(chosen, account)
		}
	}
	p := newOutPrinter(ctx, stdout)
	switch {
	case len(chosen) == 0 && email != "":
		p.note(p.optional, "No ChatGPT account signed in on this machine has that account tag or email; nothing was changed.")
		return 0
	case len(chosen) == 0:
		p.note(p.optional, "No ChatGPT account is signed in on this machine; nothing was changed.")
		return 0
	case len(chosen) > 1:
		return commandFail(stderr, 2, "keys", "more than one ChatGPT account is signed in; name the one to sign out by its account tag, which `trestle keys` shows. Nothing was changed.", "trestle keys sign-out chatgpt TAG")
	}
	name := "account " + chatGPTAccountTag(chosen[0])
	revoked, err := client.SignOut(ctx, chosen[0].ClientID)
	if err != nil {
		return commandFail(stderr, 1, "keys", fmt.Sprintf("the sign-out did not finish (%s). See what is saved:", chatGPTSignInProblem(err)), "trestle keys")
	}
	mark := p.ok
	if !revoked {
		mark = p.wait
	}
	p.note(mark, chatGPTSignedOut(name, revoked))
	p.note(p.optional, "Reviews on the ChatGPT plan need a new sign-in: trestle init")
	return 0
}

// chatGPTSignedOut says how the sign-out of the account name went.
func chatGPTSignedOut(name string, revoked bool) string {
	if revoked {
		return "Signed out of ChatGPT as " + name + ": OpenAI confirmed that the sign-in is revoked, and its tokens are deleted on this machine."
	}
	return "Signed out of ChatGPT as " + name + " on this machine: its tokens are deleted. OpenAI did not confirm that the sign-in is revoked; you can disconnect Open Trestle in your ChatGPT settings."
}
