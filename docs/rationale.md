# Design rationale

This page gives the reasons behind five of Open Trestle's design choices.
Other pages say what Open Trestle does and link here for the reasons.

## Local models and zero-data-retention providers are recommended

A review sends source code to a model: the changed code, context from the
repository around the change, and the commit messages. The
[privacy](privacy.md) page lists the details. Open Trestle recommends routes
where that code is not kept afterwards, for three reasons.

- With a model server on your own machine, Open Trestle sends the review only
  to a loopback address on that machine. What happens to it afterwards is up to
  a server that you run.
- With zero data retention (ZDR) on OpenRouter, the request is routed only to
  endpoints whose providers do not routinely store prompts or responses.
  OpenRouter's [ZDR documentation](https://openrouter.ai/docs/guides/features/zdr)
  lists the exceptions.
- The secret scanner that checks every review request matches patterns and
  misses some credential formats, so a secret in the reviewed code can reach
  the provider. The less a route retains, the less a
  missed secret costs.

So when both models have a ZDR endpoint on OpenRouter, the setup wizard offers
ZDR as the default and asks you to confirm before it continues without it.

## Providers without zero data retention still work

ZDR is a recommendation, not a condition of use.

- Not every model has a ZDR endpoint, and a review needs two models.
- Open Trestle sends a ZDR requirement only to OpenRouter. On the other remote
  providers it supports, retention is governed by the provider's terms and your
  account settings.
- Some people use one provider or one plan for every tool they run, and a
  reviewer that refused it would be of no use to them. Signing in with a
  ChatGPT plan, which is on the [roadmap](roadmap.md), is such a route.

When an OpenRouter route does not require ZDR, the review output says so, and
the choice stays with you.

## The checker should come from a different model family

One model, the finder, proposes problems, and a second model, the checker,
confirms each one, rejects it or marks it inconclusive. Setup requires the
checker to be a different model and recommends one from a different model
family. Two published results motivate the recommendation.

- A study of more than 350 models found that errors are more correlated between
  models that share a developer or an architecture
  ([Kim et al., 2025](https://proceedings.mlr.press/v267/kim25e.html)). If that
  holds for code review, a checker from the finder's family is more likely to
  share the finder's mistakes and confirm them.
- A study of models used as evaluators found that they can recognize their own
  output and tend to score it higher
  ([Panickssery et al., 2024](https://arxiv.org/abs/2404.13076)).

Neither study tested code review. The first also found that the most accurate
models make correlated errors even across developers, so a second family may
reduce shared mistakes but cannot remove them. Open Trestle has not yet
measured the effect on its own reviews, which is why a different family is
recommended and not required.

## Scripted checks run before model judgment

Open Trestle analyzes the change with scripted checks before it asks a model
anything, and gives the results to the models. The
[architecture](architecture.md#canonical-flow) page lists the checks that exist
today.

- A check with fixed rules gives the same answer for the same input, so its
  result can be reproduced and tested. A model's answer can change between
  runs.
- Running a scripted check uses no model tokens.
- Text in the reviewed repository cannot talk a script into following different
  instructions. A model reads that text, and although Open Trestle presents it
  to the model as data, no instruction can guarantee that a model treats it
  that way. See the [prompt-injection boundary](prompt-injection-boundary.md).
- The models are meant to start from checked results, not from guesses. The
  checker also receives the code the finder saw and judges each finding
  against it.

## Model-written checks never change a review's standing

A test the checker writes can make a finding concrete: it passes on the base
and fails on the head, so a person can run it and see the defect. But the model
wrote both the claim and the test, and the test's output comes from code the
model chose. So the host keeps a test only when it builds, gives the same
answer twice on each side and shows the regression. It refuses tests that
plainly reach for the source tree, processes or the network, because such a
test could fake that answer, but a determined test can get past those lists.
Even a kept test changes nothing about the status, the CI
disposition or the exit code. Only the repository's own tests can block a
change.

The checker writes each test in a request of its own, after it has judged the
findings. Judging then carries no rules or material about tests, and the test
writer sees only the finding, the code it cites and the nearest existing test,
so neither task competes with the other for the context, and a failed test
request cannot cost a verdict.

## Requests stay under a token ceiling

A model request carries at most 100,000 input tokens, and at most half the
window of a model whose window is 200,000 tokens or less. A request that fills
the window leaves no room for the answer, and every token sent is paid for and
read by the model. Sending only what the call needs keeps the cost per review
down, and the run's context manifest keeps the record of what was selected
and what was left out.

- The generation request leaves the output allowance free because the
  checker's request repeats its sources and adds the finder's candidates.
- Open Trestle has no tokenizer for every model it may call. A route's token
  count is estimated from the request's bytes, starting high at one token per
  two bytes, and is then corrected from the input tokens the provider reports
  for the bytes that were sent. The ratios are kept per setup, so the first
  request of a review, the finder's, is sized with what earlier reviews
  reported.
- A request that is still over the ceiling is refused rather than truncated,
  so a model never reviews a prompt cut at a point nobody chose.

## Requests share a prefix

Many providers and local model servers can reuse the input processing of a
prefix that matches an earlier request to the same model, when caching is
available and the prefix is long enough, and many bill cached input tokens at a
lower price. Text after the first difference is not reused. The requests of one
review repeat most of their content, so the order of what is sent decides how
much of it can be reused.

- In the chat requests Open Trestle sends, the system message comes first, and
  it must stay the trusted host contract, so
  requests with different contracts share no more than that contract's opening.
  The finder and each specialist differ in their specialist guidance at the end
  of the system message, so their payloads cannot be reused across them.
  Moving the guidance into the payload would turn trusted instructions into
  data, so it stays where it is.
- The checker requests of a review set, and the turns of a finding discussion,
  have the same contract. Their payloads put the shared output schema and
  sources first, then the candidates, then what each run derives for itself:
  the limits, which follow the route's token ratio, the memory retrieval and
  the identities. The discussion message comes last. Each request can then
  reuse almost all of the one before it.
- An investigation turn puts the sources before the tool results and keeps the
  earlier results in the order they were returned, so each turn extends the
  one before it. A read adds the lines it read as a source, so the turn after
  a read shares the one before it through its sources; the tool result then
  leaves out that text rather than send it twice. Earlier results become
  references only when a turn would not fit its ceiling, because each
  conversion changes bytes that the next turn would otherwise reuse, and a
  reference never turns back into full text, so the change happens once.
