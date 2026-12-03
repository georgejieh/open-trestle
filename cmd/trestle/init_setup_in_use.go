package main

// sayWhichSetupReviewsUse runs after a new setup is saved beside an earlier
// one. Reviews, `trestle doctor`, `trestle status`, the terminal app and
// `trestle ui` use the setup discoverSetupDirectory picks: the newest one of
// this repository that loads, unless --directory names another. It says
// whether that is the new setup, and when it is not, why the new one was
// passed over and how to use it anyway.
func (w *initWizard) sayWhichSetupReviewsUse() {
	chosen := w.defaultDirectory()
	if chosen == w.a.directory {
		w.say("  %s Reviews of this repository use this new setup from now on. The earlier one stays as it was.", w.ok)
		return
	}
	reason := "the setup in that folder was saved later"
	if repo, err := loadRepositorySetup(w.ctx, w.checkout, w.a.directory); err != nil {
		reason = "the new one cannot be read as a setup (" + err.Error() + ")"
	} else if !sameCheckout(repo.templateCheckout, w.checkout) {
		reason = "the new one names another checkout"
	}
	w.say("  %s Reviews of this repository still use %s, not this new setup: %s. Run `trestle doctor` to see more, or review with the new setup:", w.wait, initDisplayPath(chosen), reason)
	w.sayVerbatim("    trestle review --directory " + initShellQuote(w.a.directory))
}
