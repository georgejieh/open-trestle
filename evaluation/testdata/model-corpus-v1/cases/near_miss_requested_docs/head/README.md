# wordstat

Counts the lines, words and characters on standard input.

    wordstat < notes.txt

To print the counts as one JSON object, pass `--json`:

    $ printf 'a b\nc\n' | wordstat --json
    {"lines":2,"words":3,"chars":6}
