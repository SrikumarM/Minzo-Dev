// SPDX-License-Identifier: Apache-2.0
//
import { useRef, useState } from 'react';

// DropZone takes files by drag and drop or by the Browse button, which opens a real file input, so
// the keyboard reaches it too. onFiles gets the FileList. Downloads and the secure file dialogs use it.
export function DropZone({ text, multiple = false, onFiles }) {
  const [over, setOver] = useState(false);
  const input = useRef(null);
  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        if (e.dataTransfer.files.length) onFiles(e.dataTransfer.files);
      }}
      className={`mb-3.5 rounded-ctl border-2 border-dashed p-6 text-center ${over ? 'border-ink bg-tint' : 'border-ink-3'}`}
    >
      <p className="mb-2">{text}</p>
      <button type="button" onClick={() => input.current?.click()}>
        Browse…
      </button>
      <input
        ref={input}
        type="file"
        multiple={multiple}
        className="hidden"
        onChange={(e) => {
          if (e.target.files.length) onFiles(e.target.files);
          e.target.value = '';
        }}
      />
    </div>
  );
}
