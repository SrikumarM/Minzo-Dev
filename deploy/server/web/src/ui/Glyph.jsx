// SPDX-License-Identifier: Apache-2.0
//
// Glyph: an icon from lucide-react at 16px with a 1.5 stroke (ADR 0024), or the product mark,
// which stays house-drawn: a line through three stations ending at a lit one. Decorative: give
// the control that holds it a visible label or an aria-label. Status lamps stay in Icon.jsx.
// Props: name (a key of GLYPHS, or mark), size (px, default 16).
import {
  ArrowLeft,
  BookOpen,
  Bot,
  Cable,
  Check,
  ChevronDown,
  ChevronRight,
  CircleUser,
  Cpu,
  FileCode,
  Ellipsis,
  File,
  FilePlus,
  Folder,
  FolderOpen,
  FolderPlus,
  GitBranch,
  KeyRound,
  Layers,
  LayoutDashboard,
  Library,
  LogOut,
  Menu,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plus,
  ScrollText,
  Search,
  Server,
  ShieldCheck,
  Trash2,
  Users,
  Workflow,
  X,
} from 'lucide-react';

const GLYPHS = {
  dashboard: LayoutDashboard,
  pipelines: Workflow,
  environments: Server,
  templates: FileCode,
  agents: Cpu,
  tokens: KeyRound,
  robots: Bot,
  connections: Cable,
  library: Library,
  users: Users,
  roles: ShieldCheck,
  projects: Layers,
  audit: ScrollText,
  guide: BookOpen,
  account: CircleUser,
  search: Search,
  more: Ellipsis,
  close: X,
  menu: Menu,
  // the sidebar's rail switch: panel-left narrows it to the rail, panel-right widens it again
  'panel-left': PanelLeftClose,
  'panel-right': PanelLeftOpen,
  signout: LogOut,
  chevron: ChevronDown,
  next: ChevronRight,
  back: ArrowLeft,
  check: Check,
  plus: Plus,
  folder: Folder,
  branch: GitBranch,
  // the template library explorer (ui/FileTree.jsx)
  'folder-open': FolderOpen,
  file: File,
  'file-plus': FilePlus,
  'folder-plus': FolderPlus,
  rename: Pencil,
  trash: Trash2,
};

export function Glyph({ name, size = 16 }) {
  if (name === 'mark') {
    return (
      <svg viewBox="0 0 32 32" width={size + 10} height={size + 10} aria-hidden="true" focusable="false" className="shrink-0">
        <path d="M3 23 9.5 13l7 7L29 7" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" />
        <circle cx="3" cy="23" r="2.75" fill="currentColor" />
        <circle cx="9.5" cy="13" r="2.75" fill="currentColor" />
        <circle cx="16.5" cy="20" r="2.75" fill="currentColor" />
        <circle cx="29" cy="7" r="3.5" className="fill-live" />
      </svg>
    );
  }
  const Lucide = GLYPHS[name];
  return <Lucide size={size} strokeWidth={1.5} aria-hidden="true" focusable="false" className="shrink-0" />;
}
