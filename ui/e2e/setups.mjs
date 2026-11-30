// The setup sessions of the fixture server, as internal/reviewapp defines
// them. They hold no key.
const variable = "OPEN_TRESTLE_PROVIDER_OPENROUTER";
const folder = "~/.local/state/open-trestle/ledger-1a2b3c4d";
const rule =
  "The checker must be a different model from the finder. A model from another family works best, because different families tend to miss different problems.";
const providers = [
  {
    key: "openrouter",
    name: "OpenRouter",
    about:
      "Hundreds of models with one key. By default, requests go only to endpoints that keep no data.",
    detail: "Pay per token · key required",
  },
  {
    key: "ollama-cloud",
    name: "Ollama Cloud",
    about:
      "Cloud models with an API key, or through the Ollama app on this machine.",
    detail: "Subscription · key or ollama signin",
  },
  {
    key: "opencode-go",
    name: "OpenCode Go",
    about:
      "Open models on the OpenCode Go plan. Setup asks you to confirm that you read OpenCode Go's privacy terms and checked your workspace settings.",
    detail: "Subscription · key required",
  },
  {
    key: "local",
    name: "This machine",
    about:
      "A model server on this machine: Ollama, LM Studio, llama.cpp or vLLM.",
    detail: "Free · needs a capable GPU",
  },
];
const key = {
  variable,
  provider: "OpenRouter",
  saves: "~/.config/open-trestle/credentials (owner-only, mode 0600)",
  later: `trestle keys set ${variable}`,
};

function steps(rest) {
  return {
    session: "0123456789abcdef",
    revision: 1,
    phase: "steps",
    step: 1,
    repository: "~/src/ledger",
    folder,
    providers,
    rule,
    ...rest,
  };
}

const openrouter = {
  provider: "openrouter",
  destination:
    "Each review scans the selected source for secrets, then sends it to OpenRouter.",
  key,
};
const local = {
  provider: "local",
  destination:
    "Each review scans the selected source for secrets, then sends it to your local model server.",
};
const servers = [
  ["Ollama", 11434],
  ["LM Studio", 1234],
  ["llama.cpp", 9931],
  ["vLLM", 8000],
].map(([name, port]) => ({
  name,
  endpoint: `http://127.0.0.1:${port}/v1`,
  models: 0,
}));

function text(step, name, label, value = "", rest = {}) {
  return { step, name, kind: "text", label, value, ...rest };
}
const finder = (value, rest) =>
  text(
    2,
    "generation-model",
    "Finder model: looks for problems in your change",
    value,
    rest,
  );
const checker = (value, rest) =>
  text(
    2,
    "verification-model",
    "Checker model: double-checks each finding",
    value,
    rest,
  );
const models = [
  ["deepseek/deepseek-v4-flash", "DeepSeek", "$0.10", "$0.40", 163840],
  ["anthropic/claude-haiku-5.5", "Claude", "$1.00", "$5.00", 200000],
  ["qwen/qwen4-coder", "Qwen", "$0.30", "$1.20", 262144],
  ["qwen/qwen4-coder-7b", "Qwen", "$0.05", "$0.10", 32768],
  ["openai/gpt-6-mini", "GPT", "$0.25", "$2.00", 400000],
  ["vendor/<b>unusual</b>-model", "", "", "", 65536],
  ...Array.from({ length: 60 }, (_, index) => [
    `filler/model-with-a-rather-long-name-${index}`,
    "",
    "$1.00",
    "$1.00",
    32000,
  ]),
].map(([id, family, input, output, context]) => ({
  id,
  family,
  price: input && `up to ${input} in / ${output} out per million tokens`,
  notes: [
    `context ${context}`,
    ...(family ? ["zero data retention"] : []),
    ...(id.endsWith("-7b") ? ["small: weak reviews"] : []),
  ],
}));
const listed = { ...openrouter, finder: models, same_models: true };
const chosen = [
  finder("deepseek/deepseek-v4-flash"),
  checker("anthropic/claude-haiku-5.5"),
];
const facts = {
  finder_facts: [
    "zero data retention on 2 endpoints (fireworks, deepinfra)",
    "context 163840, output 32768, up to $0.10 in / $0.40 out per million tokens, structured output",
  ],
  checker_facts: [
    "zero data retention on 1 endpoint (anthropic)",
    "context 200000, output 64000, up to $1.00 in / $5.00 out per million tokens, structured output",
  ],
};
const notes = [
  "Both models have zero-data-retention endpoints. Every request will require zero data retention and use only the endpoints listed above.",
  "Limits: context 163840 and output 32768 tokens, the smallest that any pinned endpoint of either model allows.",
  "Each model request may write up to 16384 tokens.",
  "Prices: up to $1.00 input and $5.00 output per million tokens, the higher of the two models.",
].map((line) => ({ step: 2, text: line }));
const limit = (value, rest = {}) =>
  text(
    3,
    "spending-limit",
    "Spending limit for this key, USD per month",
    value,
    {
      proposed: "20",
      ...rest,
    },
  );
const spending = {
  about:
    "Open Trestle adds up the most each review could have cost. It warns you when the month's total reaches 80% of the limit, and it starts no new review once the total reaches the limit. The total is an estimate at the highest prices saved with the setup, not a bill. Open Trestle cannot see other tools that use this key, or price changes, so set a limit with your provider too if you need a firm cap.",
};
const checksQuestion =
  "Run this repository's tests inside a sandbox on this machine? It has no network and no access to your home folder or keys.";
const checks = {
  step: 4,
  name: "checks",
  kind: "yesno",
  label: checksQuestion,
  value: "no",
};
const row = (label, value, rest = {}) => ({
  label,
  value,
  state: "ok",
  ...rest,
});
const summary = [
  row("Review", "9f8e7d6c9f8e → 1a2b3c4d1a2b"),
  row("Runs on", "OpenRouter, zero data retention required on every request"),
  row("Finder", "deepseek/deepseek-v4-flash"),
  row("Checker", "anthropic/claude-haiku-5.5"),
  row("Limits", "context 163840 · output 32768 tokens"),
  row("Spending", "$20.00 a month for this key · alerts at 80% and 100%"),
  row("Key", `${variable} (not set yet)`, {
    state: "attention",
    next: [`trestle keys set ${variable}`],
  }),
  row("Folder", folder),
  row("Checks", "off"),
];
const last = {
  ...listed,
  ...facts,
  step: 5,
  questions: [...chosen, limit("20"), checks],
  spending,
  summary,
  declarations: [
    {
      title: "sending your source to OpenRouter",
      facts: [
        "each review scans the selected source for secrets, then sends it to OpenRouter for deepseek/deepseek-v4-flash and anthropic/claude-haiku-5.5",
        "every request requires zero data retention, so OpenRouter uses only zero-data-retention endpoints",
        "you have not turned on prompt logging for this key in your OpenRouter settings",
      ],
      doc: "docs/remote-model-review.md#openrouter",
    },
  ],
};
const evidence = [
  ["broker-evidence", "OpenCode Go's privacy documentation"],
  [
    "account-evidence",
    "the settings of the OpenCode Go workspace this key belongs to (your own workspace page, not a public page)",
  ],
].flatMap(([name, group], index) => [
  {
    ...text(
      5,
      `${name}-url`,
      "Address of the page you read (https://...)",
      "",
      {
        group,
        missing: index === 1,
      },
    ),
    kind: index === 0 ? "evidence" : "text",
    ...(index === 0
      ? {
          value: "https://opencode.ai/docs/go",
          fetched: "4f".repeat(32),
          fetched_from: "https://opencode.ai/docs/go/privacy",
          fetched_bytes: 48213,
        }
      : {
          value: "http://insecure.example",
          problem:
            "Use an https:// address with no ?query, #fragment or user name in it.",
        }),
  },
  ...(index === 0
    ? [
        {
          ...text(
            5,
            `${name}-record`,
            "Record this address and SHA-256?",
            "no",
            { group },
          ),
          kind: "yesno",
        },
      ]
    : [
        text(
          5,
          `${name}-digest`,
          "SHA-256 of a copy you saved, or the path to that copy (Open Trestle computes the SHA-256)",
          "",
          { group, missing: true },
        ),
      ]),
]);
const remoteChecks = [
  row("The saved settings load and are ready to send requests", ""),
  row(
    `API key variable ${variable} is set`,
    "Save the key once (the input is hidden), or export it in this shell without showing it, then check again:",
    {
      state: "attention",
      next: [
        `trestle keys set ${variable}`,
        `read -rs ${variable} && export ${variable}`,
      ],
    },
  ),
  row(
    "The secret scanner is installed (it checks every request before it leaves this machine)",
    "",
  ),
];
const change = {
  session: "0123456789abcdef",
  revision: 1,
  phase: "choose",
  step: 1,
  repository: "~/src/ledger",
  folder,
  destination:
    "OpenRouter (https://openrouter.ai/api/v1), zero data retention required on every request",
  key: { ...key, set: "saved in ~/.config/open-trestle/credentials" },
  changes: [
    {
      setting: "route",
      label: "Provider and models",
      value:
        "finder deepseek/deepseek-v4-flash, checker anthropic/claude-haiku-5.5",
    },
    {
      setting: "key",
      label: "API key",
      value: `${variable}, saved in ~/.config/open-trestle/credentials`,
    },
    {
      setting: "spending",
      label: "Spending limit",
      value: "$20.00 monthly limit",
      question: "Spending limit for this key, USD per month",
      proposed: "20.00",
    },
    {
      setting: "checks",
      label: "Repository checks",
      value: "off",
      question: checksQuestion,
      proposed: "no",
    },
  ],
};

const signinRoute =
  "Ollama on this machine passes requests for Ollama Cloud models (names ending in :cloud or -cloud) to ollama.com, using the account you signed in with (`ollama signin`). Open Trestle talks only to Ollama on this machine and needs no API key. Your source still leaves this machine: each review scans it for secrets, then Ollama sends it to Ollama Cloud.";
const cloudModels = ["gpt-oss:120b-cloud", "qwen3-coder:480b-cloud"];
const signedIn = {
  step: 2,
  provider: "ollama-cloud",
  route: "ollama-signin",
  destination: signinRoute,
  finder: cloudModels.map((id) => ({ id, notes: ["context 131072"] })),
  same_models: true,
  questions: [finder(cloudModels[0]), checker(cloudModels[1])],
  notes: [
    {
      step: 2,
      text: "If a review fails with an authentication error, run `ollama signin`.",
    },
  ],
};
const signinAbout = `The check sends one test message, "Reply with OK", to ${cloudModels[0]} through Ollama on this machine. It contains none of your code, but Ollama sends it to Ollama Cloud, and it counts toward the usage of your Ollama plan.`;

export const setups = {
  "setup-start": steps({}),
  "setup-found": steps({
    servers: [{ ...servers[0], models: 4 }, ...servers.slice(1)],
  }),
  "setup-busy": steps({ busy: true }),
  "setup-commits": steps({
    ...openrouter,
    questions: [
      text(1, "base", "Base: the starting point to compare against", "main", {
        missing: true,
        problem:
          "base main and head HEAD are the same commit (1a2b3c4d1a2b), so there is nothing to compare. Check out the branch with your changes, or pick a different base.",
      }),
      text(1, "head", "Head: the commit with your changes", "HEAD"),
    ],
  }),
  "setup-key": steps(openrouter),
  "setup-key-set": steps({
    ...openrouter,
    key: { ...key, set: "from the environment" },
  }),
  "setup-key-entered": steps({
    ...openrouter,
    key: {
      ...key,
      entered: 73,
      ending: "9f2c",
      checked:
        "OpenRouter accepted the key (one GET /api/v1/key, which costs nothing and sends no source).",
    },
  }),
  "setup-key-unusable": steps({
    ...openrouter,
    key: {
      ...key,
      unusable:
        "the saved key cannot be used: credential folder unavailable: OPEN_TRESTLE_PROVIDER_OPENROUTER must be private (0600)",
    },
  }),
  "setup-current": steps({ current: "openrouter" }),
  "setup-key-refused": steps({
    ...openrouter,
    key: {
      ...key,
      problem:
        "That is not a usable API key: it must be one line of printable characters without spaces. Paste it again.",
    },
  }),
  "setup-local": steps({
    ...local,
    servers: [{ ...servers[0], models: 4 }, ...servers.slice(1)],
    questions: [
      text(
        1,
        "endpoint",
        "Where is the finder model's server?",
        servers[0].endpoint,
        { proposed: servers[0].endpoint },
      ),
    ],
  }),
  "setup-local-none": steps({
    ...local,
    servers,
    questions: [
      text(1, "endpoint", "Where is the finder model's server?", "", {
        missing: true,
      }),
    ],
  }),
  "setup-ollama": steps({
    provider: "ollama-cloud",
    destination:
      "Each review scans the selected source for secrets, then sends it to Ollama Cloud.",
    key: { ...key, provider: "Ollama Cloud" },
    hint: {
      text: "To use the Ollama app on this machine instead, start it and sign in.",
      commands: ["ollama signin"],
      again: true,
    },
  }),
  "setup-ollama-routes": steps({
    provider: "ollama-cloud",
    route: "ollama-signin",
    routes: [
      { value: "ollama-cloud", label: "With an Ollama Cloud API key" },
      {
        value: "ollama-signin",
        label:
          "Through the Ollama app on this machine, signed in with ollama signin (no API key)",
      },
    ],
    destination: signinRoute,
  }),
  "setup-signin": steps({ ...signedIn, signin: { about: signinAbout } }),
  "setup-signin-refused": steps({
    ...signedIn,
    signin: {
      about: signinAbout,
      result:
        "Ollama on this machine is not signed in to Ollama Cloud (HTTP 401). Run this in a terminal on this machine, then send the test message again:",
      commands: ["ollama signin"],
    },
  }),
  "setup-ollama-empty": steps({
    step: 2,
    provider: "ollama-cloud",
    route: "ollama-signin",
    problem: {
      text: "your local Ollama lists 0 Ollama Cloud models, and a review needs two different ones. Sign in and add them first, for example with these commands, then check again.",
      commands: [
        "ollama signin",
        "ollama pull gpt-oss:120b-cloud",
        "ollama pull qwen3-coder:480b-cloud",
      ],
      again: true,
    },
  }),
  "setup-scanner": steps({
    ...openrouter,
    scanner: {
      text: "Open Trestle scans your source for secrets before any model sees it. This development build has no secret scanner, so it will not send source to a model. Build trestle with its scanner into a folder (see docs/remote-model-review.md):",
      commands: ["python3 tools/package_secret_scanner.py --development DIR"],
    },
    questions: [
      {
        step: 1,
        name: "anyway",
        kind: "yesno",
        label:
          "Set up anyway, and run reviews later with a trestle build that has the scanner",
        value: "no",
        missing: true,
      },
    ],
  }),
  "setup-models": steps({
    ...listed,
    step: 2,
    questions: [finder("", { missing: true }), checker("", { missing: true })],
  }),
  "setup-models-chosen": steps({
    ...listed,
    ...facts,
    step: 2,
    notes,
    questions: chosen,
  }),
  "setup-models-refused": steps({
    ...listed,
    step: 2,
    notes: [
      {
        step: 2,
        text: "vendor/<b>unusual</b>-model has no zero-data-retention endpoint on OpenRouter. If your OpenRouter account or key requires zero data retention, its requests will fail.",
        warning: true,
      },
      {
        step: 2,
        text: "The finder and the checker are both Qwen models. A checker from a different family is recommended.",
        warning: true,
      },
    ],
    questions: [
      finder("qwen/qwen4-coder"),
      checker("qwen/qwen4-coder", {
        missing: true,
        problem:
          "That is the same model as the finder. Pick a different model for the checker.",
      }),
      {
        step: 2,
        name: "without-zdr",
        kind: "yesno",
        label: "Continue without zero data retention",
        value: "no",
        missing: true,
      },
    ],
  }),
  "setup-models-unread": steps({
    ...openrouter,
    step: 2,
    notes: [
      {
        step: 2,
        text: "Could not read OpenRouter's API: no answer within 20 seconds. Type each model ID exactly (format: vendor/model-name, exactly as listed at https://openrouter.ai/models). Setup then asks for each model's limits and prices.",
        warning: true,
      },
    ],
    questions: [
      finder("", { missing: true }),
      checker("", { missing: true }),
      text(
        2,
        "context-tokens",
        "Context window in tokens (how much each model can read)",
        "4096",
        {
          missing: true,
          problem:
            "The context must be at least 8192 tokens. Type a whole number.",
        },
      ),
    ],
  }),
  "setup-spending": steps({
    ...listed,
    step: 3,
    questions: [...chosen, limit("20")],
    spending,
    notes: [{ step: 3, text: "OpenRouter reports $0.08 used this month." }],
  }),
  "setup-spending-refused": steps({
    ...listed,
    step: 3,
    questions: [
      ...chosen,
      limit("a lot", {
        missing: true,
        problem:
          "Type an amount in US dollars with at most two decimals, such as 10 or 25.50, or none.",
      }),
    ],
    spending,
  }),
  "setup-spending-unset": steps({
    ...listed,
    step: 3,
    questions: chosen,
    spending: {
      ...spending,
      unset:
        "Your plan does not charge per token, so there is no spending limit to set.",
    },
  }),
  "setup-checks": steps({
    ...listed,
    step: 4,
    questions: [...chosen, limit("20"), checks],
    sandbox:
      "The sandbox is not available on this machine (bubblewrap is not installed). Repository checks need it, so reviews would report them as not run.",
  }),
  "setup-review": steps(last),
  "setup-review-failed": steps({
    ...last,
    problem: {
      text: "saving the setup failed: the disk is full. Some files were written to ~/.local/state/open-trestle/ledger-1a2b3c4d before the refusal. Keep or inspect them, and move that folder away before you save again.",
    },
  }),
  "setup-evidence": steps({
    ...last,
    provider: "opencode-go",
    declarations: undefined,
    questions: [
      ...last.questions,
      ...evidence,
      text(
        5,
        "valid-days",
        "How many days should your privacy check stay valid (1-365)",
        "30",
      ),
    ],
  }),
  "setup-saved": {
    session: "0123456789abcdef",
    revision: 9,
    phase: "saved",
    step: 5,
    repository: "~/src/ledger",
    saved: {
      ready: false,
      folder,
      summary: "2 passed, 1 waiting",
      rows: [
        row("Setup", `Saved the setup in ${folder}`),
        row(
          "Spending",
          `Saved a $20.00 monthly limit for ${variable}, alerts at 80% and 100%.`,
        ),
        row(
          "Key",
          "The key was not saved in ~/.config/open-trestle/credentials (credential folder unavailable). This trestle ui uses it until it stops. To keep it, run this command:",
          { state: "fail", next: [`trestle keys set ${variable}`] },
        ),
        row("Checks", "Repository checks are off."),
      ],
      checks: remoteChecks,
    },
  },
  "setup-change": change,
  "setup-changed": {
    ...change,
    notice: {
      text: `Saved a $12.00 monthly limit for ${variable}, alerts at 80% and 100%.`,
    },
    saved: {
      ready: false,
      folder,
      summary: "2 passed, 1 waiting",
      rows: null,
      checks: remoteChecks,
    },
  },
  "setup-blocked": {
    session: "0123456789abcdef",
    revision: 1,
    phase: "blocked",
    step: 1,
    repository: "~/src/ledger",
    problem: {
      text: "~/.local/state/open-trestle/ledger-1a2b3c4d already contains files but no finished Open Trestle setup (an earlier setup may have stopped part-way). Nothing was changed. Inspect those files, move the folder away and check again, or use another folder from a terminal:",
      commands: ["trestle init --directory NEW_FOLDER"],
      again: true,
    },
  },
};
