// SPDX-License-Identifier: Apache-2.0
//
// Select and MultiSelect: searchable pickers for an existing object (R7), so a pool, environment,
// project, role, user, connection, pipeline or folder is chosen from the API's list, never typed.
// Each is a combobox that filters a listbox as the user types: Down and Up move through the
// matches, Enter picks one. The list is a Popover as wide as the field: a click on the field
// toggles it, and it closes on an outside click, focus leaving and Escape (which leaves a dialog
// around it open). MultiSelect shows each choice as a chip with a remove button; Backspace in the
// empty field removes the last chip. A pick closes the list in both, so a long list never stays
// over a dialog's buttons, where the next click would pick an option by mistake; a click on the
// field, Down or typing opens it again.
// Props: label, hideLabel (keep the label for screen readers only), value (Select: the chosen
// value or ''; MultiSelect: an array of values), onChange(value or array), and either options
// ([{value, label}]) or source (a list route such as /api/pools) with toOption(item) => {value, label}.
import { useEffect, useId, useRef, useState } from 'react';
import { usePoll } from '../hooks.js';
import { everyPage } from '../lib/dashboard.js';
import { Glyph } from './Glyph.jsx';
import { LABEL } from './Field.jsx';
import { Popover } from './Popover.jsx';

export function Select({ value, onChange, ...props }) {
  return <Combo {...props} picked={value ? [value] : []} onPick={onChange} />;
}

export function MultiSelect({ value, onChange, ...props }) {
  return (
    <Combo
      {...props}
      multi
      picked={value}
      onPick={(v) => onChange([...value, v])}
      onRemove={(v) => onChange(value.filter((x) => x !== v))}
    />
  );
}

// shortcut: pickers load every page of their list and filter in the browser, add a server-side name filter when a list passes about 500 items (TD-96)
function Combo({ label, hideLabel = false, options, source, toOption, picked, onPick, onRemove, multi = false }) {
  const id = useId();
  const input = useRef(null);
  const field = useRef(null);
  const loaded = usePoll(() => (source ? everyPage(source) : null), null, [source]);
  const all = options ?? loaded.data?.items.map(toOption) ?? [];
  const [query, setQuery] = useState(null); // null: not typing, the field shows the choice
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);

  const nameOf = (v) => all.find((o) => o.value === v)?.label ?? v;
  const q = (query ?? '').trim().toLowerCase();
  const matches = all.filter((o) => !(multi && picked.includes(o.value)) && o.label.toLowerCase().includes(q));
  const current = matches[Math.min(active, matches.length - 1)];

  useEffect(() => {
    if (open && active > 0) document.getElementById(`${id}-${active}`)?.scrollIntoView({ block: 'nearest' });
  }, [open, active]);

  const close = () => {
    setOpen(false);
    setQuery(null);
  };

  const pick = (o) => {
    onPick(o.value);
    setActive(0);
    close();
  };

  const keys = (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) return setOpen(true);
      const step = e.key === 'ArrowDown' ? 1 : -1;
      setActive((Math.min(active, matches.length - 1) + step + matches.length) % Math.max(matches.length, 1));
    } else if (e.key === 'Enter' && open) {
      e.preventDefault(); // picking must not submit the form around it
      if (current) pick(current);
    } else if (e.key === 'Backspace' && multi && !query && picked.length) {
      onRemove(picked.at(-1));
    }
  };

  let state = null;
  if (loaded.error) state = loaded.error.message;
  else if (source && !loaded.data) state = 'Loading';
  else if (!matches.length) state = all.length ? 'No match' : 'Nothing to choose from';

  return (
    <div className="mb-3.5 flex min-w-0 flex-col gap-[5px]">
      <label htmlFor={id} className={hideLabel ? 'sr-only' : LABEL}>
        {label}
      </label>
      <div
        ref={field}
        className="flex min-h-9 cursor-text flex-wrap items-center gap-1 rounded-ctl border border-edge bg-panel py-0.5 pr-2 pl-1 text-ink-2 has-[input:focus-visible]:outline-2 has-[input:focus-visible]:outline-offset-2 has-[input:focus-visible]:outline-live max-sm:min-h-11"
        onClick={(e) => {
          if (e.target.closest('button')) return; // a chip's remove button
          input.current.focus();
          setOpen(!open);
        }}
      >
        {multi &&
          picked.map((v) => (
            <span key={v} className="inline-flex items-center gap-0.5 rounded-chip bg-tint py-0.5 pl-2 text-sm font-semibold text-ink">
              {nameOf(v)}
              <button type="button" className="icon h-6 min-h-6 w-6" aria-label={`Remove ${nameOf(v)}`} onClick={() => onRemove(v)}>
                <Glyph name="close" />
              </button>
            </span>
          ))}
        <input
          ref={input}
          id={id}
          role="combobox"
          aria-expanded={open}
          aria-controls={`${id}-list`}
          aria-autocomplete="list"
          aria-activedescendant={open && current ? `${id}-${matches.indexOf(current)}` : undefined}
          autoComplete="off"
          className="min-h-8 min-w-16 flex-1 border-0 bg-transparent px-1.5 py-1 text-ink outline-none max-sm:min-h-10"
          value={query ?? (multi ? '' : nameOf(picked[0] ?? ''))}
          onChange={(e) => {
            setQuery(e.target.value);
            setOpen(true);
            setActive(0);
          }}
          onKeyDown={keys}
        />
        {/* at the right end, also when the chips push it to a line of its own */}
        <span className="ml-auto inline-flex">
          <Glyph name="chevron" />
        </span>
      </div>
      <Popover
        id={`${id}-list`}
        role="listbox"
        aria-label={label}
        open={open}
        anchor={field}
        onClose={close}
        matchWidth
        className="p-1"
        onMouseDown={(e) => e.preventDefault()} // keep focus in the field
      >
        {matches.map((o, i) => (
          <div
            key={o.value}
            id={`${id}-${i}`}
            role="option"
            aria-selected={o === current}
            className="flex cursor-pointer items-center justify-between gap-2 rounded-chip px-2.5 py-1.5 aria-selected:bg-tint"
            onClick={() => pick(o)}
          >
            {o.label}
            {!multi && picked[0] === o.value && <Glyph name="check" />}
          </div>
        ))}
        {state && <div className="px-2.5 py-1.5 text-ink-2">{state}</div>}
      </Popover>
    </div>
  );
}
