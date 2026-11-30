package main

import (
	"context"
	"slices"
	"strings"

	"github.com/georgejieh/open-trestle/modelcatalog"
)

// A front end without a terminal runs the wizard's own steps with a form in
// place of the prompt. The answers given so far are the wizard's flags, and
// the steps run again after each change: a question becomes a field, with its
// answer, its proposal and what is wrong with it, and nothing is asked twice.
// What the steps read (model lists, the local servers) is kept for the next
// run. Without a form the methods below do nothing, so the steps call them
// in a terminal too.

type initForm struct {
	step   int
	fields []*initField
	notes  []initFormNote
	// facts by role, and the models offered by flag.
	roleFacts map[string][]string
	offered   map[string][]modelcatalog.Model

	found      []initLocalServer
	looked     bool
	failed     map[string]bool // model lists that could not be read
	usageLines []string
	usageRead  bool
	readable   map[string]bool // pairs of commits that a review can read
	// digests are the hashed copies by question. Each lasts as long as its
	// answer.
	digests  map[string]string
	evidence string // the evidence item being asked
}

// initField is one question of a step. missing is a field that the step
// cannot go on without.
type initField struct {
	step                                           int
	name, group, question, value, proposed, reason string
	yesNo, missing                                 bool
}

type initFormNote struct {
	step    int
	text    string
	warning bool
}

// restart forgets the questions, and keeps what was read.
func (f *initForm) restart() {
	f.fields, f.notes, f.roleFacts, f.offered = nil, nil, map[string][]string{}, map[string][]modelcatalog.Model{}
}

// reread forgets what was read from the network.
func (f *initForm) reread() {
	f.found, f.looked, f.failed, f.usageLines, f.usageRead = nil, false, nil, nil, false
}

// complete reports whether the step has no missing answer.
func (f *initForm) complete(step int) bool {
	return !slices.ContainsFunc(f.fields, func(field *initField) bool { return field.step == step && field.missing })
}

// field is the field with this name, added to the step when it is new.
func (f *initForm) field(name, question string) *initField {
	for _, field := range f.fields {
		if field.name == name {
			return field
		}
	}
	field := &initField{step: f.step, name: name, group: f.evidence, question: question}
	f.fields = append(f.fields, field)
	return field
}

// answer is the valid answer to a question, or "" while there is none.
func (f *initForm) answer(q initQuestion, answers map[string]string) string {
	field := f.field(q.flag, q.question)
	raw, given := answers[q.flag]
	field.value, field.proposed, field.reason, field.missing = raw, q.proposed, "", false
	if !given {
		field.value = q.proposed
		if field.missing = !q.acceptProposal || q.proposed == ""; field.missing {
			return ""
		}
		raw = q.proposed
	}
	value, err := q.validate(strings.TrimSpace(raw))
	if err != nil {
		field.reason, field.missing = err.Error(), true
		return ""
	}
	return value
}

// confirm is the answer to a yes or no question, the default while there is
// none.
func (f *initForm) confirm(name, question string, yes bool, answers map[string]string) bool {
	field := f.field(name, question)
	if raw, given := answers[name]; given {
		yes = raw == "yes"
	}
	field.yesNo, field.value = true, "no"
	if yes {
		field.value = "yes"
	}
	return yes
}

// require is a statement the operator has to agree with to go on.
func (f *initForm) require(name, question string, answers map[string]string) {
	agreed := f.confirm(name, question, false, answers)
	f.field(name, question).missing = !agreed
}

// fail says what is wrong with a field.
func (f *initForm) fail(name, reason string) {
	field := f.field(name, "")
	field.reason, field.missing = reason, true
}

func (f *initForm) note(text string, warning bool) {
	if f != nil && text != "" {
		f.notes = append(f.notes, initFormNote{step: f.step, text: text, warning: warning})
	}
}

func (f *initForm) facts(role string, lines []string) {
	if f != nil {
		f.roleFacts[role] = lines
	}
}

func (f *initForm) offer(flagName string, models []modelcatalog.Model) {
	if f != nil {
		f.offered[flagName] = models
	}
}

// reads reports whether a form reads this model list: not again once it
// could not be read.
func (f *initForm) reads(list string) bool { return f != nil && !f.failed[list] }

func (f *initForm) unread(list string) {
	if f == nil {
		return
	}
	if f.failed == nil {
		f.failed = map[string]bool{}
	}
	f.failed[list] = true
}

// servers are the local model servers that answer, looked for once in a form.
func (f *initForm) servers(ctx context.Context) []initLocalServer {
	if f == nil {
		return initDetectLocalServers(ctx)
	}
	if !f.looked {
		f.found, f.looked = initDetectLocalServers(ctx), true
	}
	return f.found
}

// usage is what the provider says about the key, read once in a form.
func (f *initForm) usage(read func() []string) []string {
	if f == nil {
		return read()
	}
	if !f.usageRead {
		f.usageLines, f.usageRead = read(), true
	}
	return f.usageLines
}

// formSelection is stepSelection in a form: the change against the default
// branch, or the commits given when that has nothing to compare.
func (w *initWizard) formSelection() error {
	f := w.form
	normalize := func(value string) (string, error) { return initNormalizeSelection(w.ctx, w.checkout, value) }
	head := "HEAD"
	base, _ := initDefaultMergeBase(w.ctx, w.checkout, head)
	given, problem := w.flags["base"] != "" || w.flags["head"] != "", ""
	var source localCheckoutSource
	if base != "" && !given {
		source, problem = w.resolvePair(base, head)
	}
	if given || base == "" || problem != "" {
		base = f.answer(initQuestion{flag: "base", question: initBaseQuestion, proposed: base, acceptProposal: given, validate: normalize}, w.flags)
		head = f.answer(initQuestion{flag: "head", question: initHeadQuestion, proposed: head, acceptProposal: true, validate: normalize}, w.flags)
		if base != "" && head != "" {
			source, problem = w.resolvePair(base, head)
		}
		if problem != "" {
			f.fail("base", problem)
		}
		if base == "" || head == "" || problem != "" {
			return nil
		}
	}
	w.a.base, w.a.head, w.a.source = base, head, source
	commits := source.base + " " + source.head
	if f.readable[commits] {
		return nil
	}
	if err := w.sourcePreflight(); err != nil {
		return err
	}
	if f.readable == nil {
		f.readable = map[string]bool{}
	}
	f.readable[commits] = true
	return nil
}

// formEvidence is one evidence item in a form: an address, and the SHA-256
// of what was read there, fetched and confirmed, or given. A saved copy is
// read once for each answer that names it.
func (w *initWizard) formEvidence(item initEvidence, address, copied initQuestion) string {
	w.form.evidence = item.description
	defer func() { w.form.evidence = "" }()
	location := w.form.answer(address, w.flags)
	if got, ok := w.fetched[location]; ok && !item.account {
		if w.form.confirm(item.flag+"-record", initRecordEvidence, false, w.flags) {
			return got.url + "," + got.digest
		}
	}
	hash := copied.validate
	copied.validate = func(value string) (string, error) {
		if digest, known := w.form.digests[copied.flag]; known {
			return digest, nil
		}
		digest, err := hash(value)
		if err == nil {
			if w.form.digests == nil {
				w.form.digests = map[string]string{}
			}
			w.form.digests[copied.flag] = digest
		}
		return digest, err
	}
	digest := w.form.answer(copied, w.flags)
	if location == "" || digest == "" {
		return ""
	}
	return location + "," + digest
}
