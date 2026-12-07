def trestle_md_escapes: {"&": "&amp;", "<": "&lt;", ">": "&gt;", "@": "​@​", "\\": "\\\\", "*": "\\*", "_": "\\_", "[": "\\[", "]": "\\]", "(": "\\(", ")": "\\)", "#": "\\#", "!": "\\!", "|": "\\|", "`": "\\`", "~": "\\~"};
def trestle_md:
  tostring
  | gsub("\r\n|\n|\r"; " ")
  | gsub("(?<c>[&<>@\\\\*_\\[\\]()#!|`~])"; trestle_md_escapes[.c])
  | gsub("(?<=[A-Za-z0-9]):(?=[^ ])"; "​:")
  | gsub("(?<![A-Za-z0-9])(?<w>[Ww][Ww][Ww])\\."; "\(.w)​.");
def trestle_md_code:
  tostring
  | if . == "" or test("[`\r\n]") then trestle_md else "`" + gsub("\\|"; "\\|") + "`" end;
def trestle_reviewdog:
  (.runs[]?.results[]?.message.text) |= (if type == "string" then trestle_md else . end)
  | del(.runs[]?.results[]?.message.markdown);
def trestle_summary:
  .runs[0] as $r
  | "## Open Trestle review\n\n"
    + "Status: **\($r.properties.trestleModelReviewStatus | trestle_md)** (run: \($r.properties.trestleRunStatus | trestle_md), CI disposition: \($r.properties.trestleCiDisposition | trestle_md)); verified findings: \($r.results | length).\n\n"
    + ([$r.invocations[]?.toolExecutionNotifications[]? | "> \(.level | trestle_md): \(.message.text | trestle_md)\n"] | join(""))
    + "\n"
    + ([$r.results[]? | "- **\(.properties.trestleReviewSeverity // .level | trestle_md)** \("\(.locations[0].physicalLocation.artifactLocation.uri):\(.locations[0].physicalLocation.region.startLine)" | trestle_md_code) \(.message.text | trestle_md)\(if .properties.trestleFixGuidance then "\n  - Unverified model guidance: \(.properties.trestleFixGuidance | trestle_md)" else "" end)\(if .properties.trestleSeverityNote then "\n  - Severity: the host lowered the level from \(.properties.trestleSeverityNote.from | trestle_md) to \(.properties.trestleSeverityNote.to | trestle_md) (\(.properties.trestleSeverityNote.reason | trestle_md))" else "" end)\n"] | join(""))
    + "\n_The review is bounded and is not a clearance. Fix guidance is model text the verifier did not check._\n";
