// SPDX-License-Identifier: Apache-2.0
//
// Glyph: an icon from lucide-react at 16px with a 1.5 stroke (ADR 0024), or the product mark,
// which stays house-drawn: the AgentHall hall, a roof over three pipeline pillars. Decorative: give
// the control that holds it a visible label or an aria-label. Status lamps stay in Icon.jsx.
// Props: name (a key of GLYPHS, or mark), size (px, default 16).
import {
  ArrowLeft,
  Ban,
  Bell,
  BookOpen,
  Archive,
  Bot,
  Cable,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  CircleUser,
  Cpu,
  DatabaseBackup,
  Download,
  FileCode,
  Ellipsis,
  Eye,
  File,
  FilePlus,
  Folder,
  FolderOpen,
  FolderPlus,
  GitBranch,
  KeyRound,
  Layers,
  LayoutDashboard,
  LockKeyhole,
  Library,
  LogOut,
  Menu,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcwKey,
  ScrollText,
  Search,
  Server,
  Settings2,
  ShieldCheck,
  ShieldOff,
  Trash2,
  UserCheck,
  Users,
  Workflow,
  X,
} from 'lucide-react';

const GLYPHS = {
  retention: Archive,
  'retention-defaults': Settings2,
  backups: DatabaseBackup,
  'sign-in': LockKeyhole,
  dashboard: LayoutDashboard,
  pipelines: Workflow,
  environments: Server,
  templates: FileCode,
  agents: Cpu,
  tokens: KeyRound,
  downloads: Download,
  export: Download,
  robots: Bot,
  connections: Cable,
  notifications: Bell,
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
  ban: Ban,
  play: Play,
  history: ScrollText,
  clone: Copy,
  view: Eye,
  enable: UserCheck,
  'reset-password': RotateCcwKey,
  resync: RefreshCw,
  'mfa-off': ShieldOff,
};

export function Glyph({ name, size = 16 }) {
  if (name === 'mark') {
    return (
      <svg viewBox="0 0 32 32" width={size + 10} height={size + 10} aria-hidden="true" focusable="false" className="shrink-0">
        <path d="M4 12 16 4.5 28 12M4 28h24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" />
        <path d="M9 17v8M16 17v8M23 17v8" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
        {/* The brand amber, fixed in both themes (docs/assets/logo.svg). */}
        <circle cx="9" cy="15" r="2" fill="#E8A23A" />
        <circle cx="16" cy="15" r="2" fill="#E8A23A" />
        <circle cx="23" cy="15" r="2" fill="#E8A23A" />
      </svg>
    );
  }
  const Lucide = GLYPHS[name];
  return <Lucide size={size} strokeWidth={1.5} aria-hidden="true" focusable="false" className="shrink-0" />;
}
