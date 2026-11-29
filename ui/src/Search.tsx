import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import {
  location,
  modifierName,
  recordedWhen,
  shortCommit,
  verdict,
  verdictLine,
} from "./format";
import { SearchIcon } from "./Icons";
import { SeverityBadge } from "./parts";
import {
  findFindings,
  findReviews,
  matches,
  recentReviews,
  shownMatches,
} from "./matching";
import type { HistoryRecord } from "./types";

export interface SearchCommand {
  label: string;
  icon: ReactNode;
  run: () => void;
}

interface Option {
  id: string;
  icon?: ReactNode;
  title: string;
  detail?: string;
  aside?: ReactNode;
  run: () => void;
}

interface Props {
  commands: SearchCommand[];
  // history is null until it is read; error is set when it cannot be.
  history: HistoryRecord[] | null;
  error: boolean;
  onOpen: (record: HistoryRecord, finding?: string) => void;
  onClose: () => void;
}

// isSearchKey reports Ctrl-K, or Cmd-K on a Mac.
export function isSearchKey(event: {
  key: string;
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}): boolean {
  const mac = modifierName() === "Cmd";
  return (
    event.key.toLowerCase() === "k" &&
    event.metaKey === mac &&
    event.ctrlKey === !mac &&
    !event.altKey &&
    !event.shiftKey
  );
}

// SearchDialog searches the commands, the reviews and the findings of the
// history. The input keeps the focus; the arrow keys move through the results.
export function SearchDialog({
  commands,
  history,
  error,
  onOpen,
  onClose,
}: Props) {
  const [query, setQuery] = useState("");
  const [at, setAt] = useState(0);
  const dialog = useRef<HTMLDialogElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const words = query.trim();

  // Closing gives the focus back to what had it.
  useLayoutEffect(() => {
    const element = dialog.current;
    if (!element?.open) {
      element?.showModal();
    }
    return () => element?.close();
  }, []);

  const records = history ?? [];
  const reviews =
    words === ""
      ? records.slice(0, recentReviews)
      : findReviews(records, words);
  const findings = words === "" ? [] : findFindings(records, words);
  const groups: { name: string; total: number; options: Option[] }[] = [
    {
      name: "Commands",
      total: 0,
      options: commands
        .filter((command) => matches(command.label, words))
        .map((command) => ({
          id: command.label,
          icon: command.icon,
          title: command.label,
          run: command.run,
        })),
    },
    {
      name: words === "" ? "Recent reviews" : "Reviews",
      total: reviews.length,
      options: reviews.slice(0, shownMatches).map((record) => {
        const result = verdict(record.review);
        return {
          id: record.id,
          icon: <span className={`dot tone-${result.tone}`} />,
          title: record.review.branch || recordedWhen(record.recorded_at),
          detail: `${verdictLine(result)} · ${shortCommit(record.review.base)} → ${shortCommit(record.review.head)}`,
          aside: record.review.branch && recordedWhen(record.recorded_at),
          run: () => onOpen(record),
        };
      }),
    },
    {
      name: "Findings",
      total: findings.length,
      options: findings.slice(0, shownMatches).map(({ record, finding }) => ({
        id: `${record.id} ${finding.identity}`,
        title: finding.title,
        detail: [
          location(finding),
          record.review.branch ?? "",
          recordedWhen(record.recorded_at),
        ]
          .filter((part) => part !== "")
          .join(" · "),
        aside: <SeverityBadge finding={finding} />,
        run: () => onOpen(record, finding.identity),
      })),
    },
  ].filter((group) => group.options.length > 0);
  const options = groups.flatMap((group) => group.options);
  const active = Math.min(at, options.length - 1);
  const activeId = active >= 0 ? `search-option-${active}` : undefined;

  useLayoutEffect(() => {
    list.current
      ?.querySelector("[aria-selected='true']")
      ?.scrollIntoView?.({ block: "nearest" });
  }, [activeId, query]);

  const choose = (option: Option | undefined) => {
    if (option) {
      dialog.current?.close();
      onClose();
      option.run();
    }
  };

  let note = "";
  if (history === null) {
    note = error ? "The reviews cannot be read." : "Reading the reviews…";
  } else if (options.length === 0) {
    note = `Nothing matches “${words}”.`;
  }

  return (
    <dialog
      ref={dialog}
      className="search"
      aria-label="Search"
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
      onClose={() => {
        if (!dialog.current?.open) {
          onClose();
        }
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={(event) => {
        // The keys of the screen beneath do nothing here.
        event.stopPropagation();
        if (isSearchKey(event)) {
          event.preventDefault();
          onClose();
        }
      }}
    >
      <div className="search-panel">
        <div className="search-head">
          <SearchIcon />
          <input
            className="search-input"
            type="text"
            role="combobox"
            aria-label="Search reviews, findings and commands"
            aria-autocomplete="list"
            aria-expanded={options.length > 0}
            aria-controls={options.length > 0 ? "search-list" : undefined}
            aria-activedescendant={activeId}
            placeholder="Reviews, findings and commands"
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setAt(0);
            }}
            onKeyDown={(event) => {
              if (event.nativeEvent.isComposing || options.length === 0) {
                return;
              }
              const step =
                event.key === "ArrowDown"
                  ? 1
                  : event.key === "ArrowUp"
                    ? -1
                    : 0;
              if (step !== 0) {
                event.preventDefault();
                setAt((active + step + options.length) % options.length);
              } else if (event.key === "Enter") {
                event.preventDefault();
                choose(options[active]);
              }
            }}
          />
          <button
            type="button"
            className="button button-small"
            onClick={onClose}
          >
            Close
          </button>
        </div>
        {options.length > 0 && (
          <div
            ref={list}
            id="search-list"
            className="search-list"
            role="listbox"
            aria-label="Results"
          >
            {groups.map((group, groupIndex) => (
              <div
                key={group.name}
                role="group"
                aria-labelledby={`search-group-${groupIndex}`}
              >
                <div
                  id={`search-group-${groupIndex}`}
                  className="search-group caption"
                  role="presentation"
                >
                  {group.name}
                  {group.total > shownMatches &&
                    words !== "" &&
                    `, first ${shownMatches} of ${group.total}`}
                </div>
                {group.options.map((option) => {
                  const index = options.indexOf(option);
                  return (
                    <div
                      key={option.id}
                      id={`search-option-${index}`}
                      className="search-option"
                      role="option"
                      aria-selected={index === active}
                      onMouseDown={(event) => event.preventDefault()}
                      onMouseMove={() => setAt(index)}
                      onClick={() => choose(option)}
                    >
                      {option.icon && (
                        <span className="search-icon" aria-hidden="true">
                          {option.icon}
                        </span>
                      )}
                      <span className="search-text">
                        <span>{option.title}</span>
                        {option.detail && (
                          <span className="caption">{option.detail}</span>
                        )}
                      </span>
                      {option.aside && (
                        <span className="search-aside caption">
                          {option.aside}
                        </span>
                      )}
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
        )}
        {note !== "" && <p className="search-note muted">{note}</p>}
        <p className="visually-hidden" role="status">
          {note !== ""
            ? note
            : `${options.length} ${options.length === 1 ? "result" : "results"}`}
        </p>
        <p className="search-keys caption">
          <span>
            <kbd>↑</kbd> <kbd>↓</kbd> Move
          </span>
          <span>
            <kbd>Enter</kbd> Open
          </span>
          <span>
            <kbd>Esc</kbd> Close
          </span>
        </p>
      </div>
    </dialog>
  );
}
