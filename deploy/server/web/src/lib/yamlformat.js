// SPDX-License-Identifier: Apache-2.0
//
// YAML helpers of the code editor (ADR 0027), on the yaml package: problems lists the parse errors
// and warnings of a text with their offsets, and format re-prints a text at two-space indentation,
// keeping comments, key order and ${{ }} expressions. Pure: node --test loads it.
import { parseDocument, parseAllDocuments } from 'yaml';

const OPTIONS = { keepSourceTokens: false, prettyErrors: true, uniqueKeys: false };

// problems returns [{from, to, severity, message}] for text: offsets into text, severity error or
// warning. The compiler judges the pipeline; these are only what the YAML parser sees.
export function problems(text) {
  const out = [];
  for (const doc of parseAllDocuments(text, OPTIONS)) {
    for (const [list, severity] of [
      [doc.errors ?? [], 'error'],
      [doc.warnings ?? [], 'warning'],
    ]) {
      for (const e of list) {
        const [from, to] = e.pos ?? [0, 0];
        out.push({ from, to: Math.max(to, from), severity, message: e.message.split('\n')[0] });
      }
    }
  }
  return out;
}

// format returns text re-printed, or throws the first parse error so nothing is lost: a text the
// parser rejects is never rewritten. Long lines stay on one line.
export function format(text) {
  const doc = parseDocument(text, OPTIONS);
  if (doc.errors.length > 0) throw new Error(doc.errors[0].message.split('\n')[0]);
  const out = doc.toString({ indent: 2, indentSeq: true, lineWidth: 0, minContentWidth: 0, flowCollectionPadding: true });
  return text.trim() === '' ? text : out;
}
