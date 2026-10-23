// SPDX-License-Identifier: Apache-2.0
//
// Select and MultiSelect: searchable pickers for an existing object (R7), so a pool, environment,
// project, role, user, connection, pipeline or folder is chosen from the API's list, never typed.
// Each is a combobox that filters a listbox as the user types: Down and Up move through the
// matches, Enter picks one, Escape closes the list. MultiSelect shows each choice as a chip with a
// remove button; Backspace in the empty field removes the last chip.
// Props: label, hideLabel (keep the label for screen readers only), value (Select: the chosen
// value or ''; MultiSelect: an array of values), onChange(value or array), and either options
// ([{value, label}]) or source (a list route such as /api/pools) with toOption(item) => {value, label}.
import { useId, useRef, useState } from 'react';
import { usePoll } from '../hooks.js';
import { everyPage } from '../lib/dashboard.js';
import { Glyph } from './Glyph.jsx';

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
  const loaded = usePoll(() => (source ? everyPage(source) : null), null, [source]);
  const all = options ?? loaded.data?.items.map(toOption) ?? [];
  const [query, setQuery] = useState(null); // null: not typing, the field shows the choice
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);

  const nameOf = (v) => all.find((o) => o.value === v)?.label ?? v;
  const q = (query ?? '').trim().toLowerCase();
  const matches = all.filter((o) => !(multi && picked.includes(o.value)) && o.label.toLowerCase().includes(q));
  const current = matches[Math.min(active, matches.length - 1)];

  const pick = (o) => {
    onPick(o.value);
    setQuery(null);
    setOpen(multi);
    setActive(0);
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
    } else if (e.key === 'Escape' && open) {
      e.preventDefault(); // close the list, not the side sheet around it
      setOpen(false);
      setQuery(null);
    } else if (e.key === 'Backspace' && multi && !query && picked.length) {
      onRemove(picked.at(-1));
    }
  };

  let state = null;
  if (loaded.error) state = loaded.error.message;
  else if (source && !loaded.data) state = 'Loading';
  else if (!matches.length) state = all.length ? 'No match' : 'Nothing to choose from';

  return (
    <div className={multi ? 'combo multi' : 'combo'}>
      <label htmlFor={id} className={hideLabel ? 'sr-only' : 'field-label'}>
        {label}
      </label>
      <div
        className="combo-box"
        onClick={() => {
          input.current.focus();
          setOpen(true);
        }}
      >
        {multi &&
          picked.map((v) => (
            <span key={v} className="token">
              {nameOf(v)}
              <button type="button" className="icon" aria-label={`Remove ${nameOf(v)}`} onClick={() => onRemove(v)}>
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
          value={query ?? (multi ? '' : nameOf(picked[0] ?? ''))}
          onChange={(e) => {
            setQuery(e.target.value);
            setOpen(true);
            setActive(0);
          }}
          onKeyDown={keys}
          onBlur={() => {
            setOpen(false);
            setQuery(null);
          }}
        />
        <Glyph name="chevron" />
      </div>
      <ul id={`${id}-list`} role="listbox" aria-label={label} className="listbox" hidden={!open}>
        {matches.map((o, i) => (
          <li
            key={o.value}
            id={`${id}-${i}`}
            role="option"
            aria-selected={o === current}
            onMouseDown={(e) => e.preventDefault()} // keep focus in the field
            onClick={() => pick(o)}
          >
            {o.label}
            {!multi && picked[0] === o.value && <Glyph name="check" />}
          </li>
        ))}
        {state && <li className="listbox-state">{state}</li>}
      </ul>
    </div>
  );
}
