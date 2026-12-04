// SPDX-License-Identifier: Apache-2.0
//
// The code editor's key map as the help popover shows it, in groups. A row is {keys, mac, what}:
// keys lists the alternatives, a space inside one is a chord (press the first, then the second),
// and mac replaces them on macOS where they differ. Mod is Ctrl, or Cmd on macOS; Alt is Option
// there. The bindings themselves live in ui/CodeEditor.jsx; keep the two in step. Pure: no DOM,
// so node --test loads it.
export const KEY_GROUPS = [
  {
    name: 'Selection',
    rows: [
      { keys: ['Alt+Shift+Arrows', 'Mod+Shift+Alt+Arrows'], what: 'Column (box) selection' },
      { keys: ['Ctrl+Alt+drag', 'Alt+drag'], what: 'Box selection with the mouse' },
      { keys: ['Ctrl+Alt+click'], what: 'Box from the cursor to the click, no dragging' },
      { keys: ['Mod+D'], what: 'Select the next occurrence' },
      { keys: ['Mod+Shift+L', 'Alt+Enter'], what: 'Select all occurrences' },
      { keys: ['Mod+L'], mac: ['Ctrl+L'], what: 'Select the line; repeat to extend' },
      { keys: ['Mod+I'], what: 'Select the enclosing block' },
      { keys: ['Mod+A'], what: 'Select all' },
    ],
  },
  {
    name: 'Multi-cursor',
    rows: [
      { keys: ['Mod+click'], what: 'Add a cursor' },
      { keys: ['Mod+Alt+Up', 'Mod+Alt+Down'], what: 'Add a cursor above or below' },
      { keys: ['Alt+U', 'Shift+Alt+U'], what: 'Undo or redo the last cursor change' },
      { keys: ['Esc'], what: 'Back to one cursor; closes search' },
    ],
  },
  {
    name: 'Lines',
    rows: [
      { keys: ['Alt+Up', 'Alt+Down'], what: 'Move the line or lines' },
      { keys: ['Mod+Shift+D'], what: 'Duplicate the line or selection' },
      { keys: ['Mod+Shift+K'], what: 'Delete the line' },
      { keys: ['Mod+Enter', 'Mod+Shift+Enter'], what: 'Insert a line below or above' },
      { keys: ['Mod+J'], what: 'Join the line with the next' },
      { keys: ['Tab', 'Shift+Tab'], what: 'Indent or outdent' },
      { keys: ['Mod+]', 'Mod+['], what: 'Indent or outdent' },
      { keys: ['Mod+/'], what: 'Toggle a # comment' },
      { keys: ['Mod+Shift+U', 'Mod+U'], what: 'UPPERCASE or lowercase the selection' },
      { keys: ['Mod+Backspace', 'Mod+Delete'], what: 'Delete the word before or after' },
      { keys: ['Mod+Shift+Backspace'], what: 'Delete to the start of the line' },
      { keys: ['Home'], what: 'First character of the line, then column 1' },
      { keys: ['Mod+Shift+F'], what: 'Re-indent the selection' },
      { keys: ['Shift+Alt+F'], what: 'Format the whole document' },
    ],
  },
  {
    name: 'Folding',
    rows: [
      { keys: ['Mod+Shift+[', 'Mod+Shift+]'], mac: ['Cmd+Alt+[', 'Cmd+Alt+]'], what: 'Fold or unfold the block' },
      { keys: ['Mod+K Mod+0', 'Ctrl+Alt+['], what: 'Fold all' },
      { keys: ['Mod+K Mod+J', 'Ctrl+Alt+]'], what: 'Unfold all' },
    ],
  },
  {
    name: 'Search',
    rows: [
      { keys: ['Mod+F'], what: 'Find' },
      { keys: ['Mod+H'], mac: ['Cmd+Alt+F'], what: 'Find and replace' },
      { keys: ['F3', 'Shift+F3'], what: 'Next or previous match' },
      { keys: ['Mod+G'], what: 'Go to line' },
      { keys: ['Mod+Shift+\\'], what: 'Jump to the matching bracket' },
    ],
  },
  {
    name: 'Completion',
    rows: [
      { keys: ['Ctrl+Space'], what: 'Open the suggestions' },
      { keys: ['Tab', 'Enter'], what: 'Accept the highlighted suggestion' },
      { keys: ['Up', 'Down'], what: 'Move through the suggestions' },
      { keys: ['Esc'], what: 'Close the suggestions' },
    ],
  },
  {
    name: 'File',
    rows: [
      { keys: ['Mod+S'], what: 'Save' },
      { keys: ['Mod+Z', 'Mod+Y'], mac: ['Cmd+Z', 'Cmd+Shift+Z'], what: 'Undo or redo' },
      { keys: ['Esc Tab'], what: 'Leave the editor (Tab alone indents)' },
    ],
  },
];

// formatKeys writes one binding for the platform: Mod becomes Ctrl or Cmd and Alt becomes Option on a Mac.
export function formatKeys(keys, mac) {
  return keys
    .split(' ')
    .map((chord) => chord.replace(/\bMod\b/g, mac ? 'Cmd' : 'Ctrl').replace(/\bAlt\b/g, mac ? 'Option' : 'Alt'))
    .join(', then ');
}

// isMac says whether the browser runs on macOS.
export const isMac = (nav = globalThis.navigator) => /Mac|iPhone|iPad/.test(nav?.platform ?? '');
