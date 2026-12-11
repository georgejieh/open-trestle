def yu_pull_request_query:
  {query: "query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { pullRequest(number: $number) { closingIssuesReferences(first: 3) { nodes { number repository { nameWithOwner } } } } } }",
   variables: {owner: $owner, name: $name, number: ($number | tonumber)}};
def yu_issue_references:
  [.data.repository.pullRequest.closingIssuesReferences.nodes[]?
   | select(type == "object" and (.number | type) == "number" and (.repository.nameWithOwner | type) == "string")
   | "\(.repository.nameWithOwner)#\(.number)"
   | select(test("^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}#[1-9][0-9]{0,8}$"))][:3][];
def yu_utf8_bytes: if . < 128 then 1 elif . < 2048 then 2 elif . < 65536 then 3 else 4 end;
def yu_pull_request_note:
  (.pull_request.title // "" | tostring) as $title
  | (.pull_request.body // "" | tostring) as $body
  | if ($title + $body | test("^\\s*$")) then ""
    else "Pull request title and description, written by its author:\n\n\($title)\n\n\($body)"
      | gsub("\r\n"; "\n")
      | explode
      | map(select(. == 9 or . == 10 or (. >= 32 and . != 127 and (. < 128 or . > 159) and (. < 55296 or . > 57343))))
      | .[:4096]
      | reduce .[] as $c ({bytes: 0, out: [], full: false};
          if .full then .
          elif .bytes + ($c | yu_utf8_bytes) <= 4096 then .bytes += ($c | yu_utf8_bytes) | .out += [$c]
          else .full = true end)
      | .out
      | implode
    end;
