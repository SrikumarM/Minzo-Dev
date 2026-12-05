// SPDX-License-Identifier: Apache-2.0
//
// Glyph: an icon from lucide-react at 16px with a 1.5 stroke (ADR 0024), or the product mark,
// which stays house-drawn: the "o" of Minzo as a status ring with a dot. Decorative: give
// the control that holds it a visible label or an aria-label. Status lamps stay in Icon.jsx.
// Props: name (a key of GLYPHS, or mark), size (px, default 16).
import {
  ArrowLeft,
  Ban,
  Bell,
  BookOpen,
  Building2,
  Archive,
  Cable,
  Check,
  CircleAlert,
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
  Maximize2,
  Menu,
  Minimize2,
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
  organization: Building2,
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
  alert: CircleAlert,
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
  maximize: Maximize2,
  minimize: Minimize2,
  view: Eye,
  enable: UserCheck,
  'reset-password': RotateCcwKey,
  resync: RefreshCw,
  'mfa-off': ShieldOff,
};

export function Glyph({ name, size = 16 }) {
  if (name === 'mark') {
    return (
      <svg viewBox="0 0 24 24" width={size + 10} height={size + 10} aria-hidden="true" focusable="false" className="shrink-0">
        <path d="M20.55 15.11Q19.31 18.51 16.08 20.13Q12.85 21.75 9.39 20.72Q5.93 19.68 4.12 16.55Q2.31 13.42 3.15 9.9Q3.98 6.38 7 4.4Q10.02 2.41 13.58 3.04Q14.66 3.23 15.11 3.87Q15.56 4.5 15.36 5.59Q14.98 7.75 12.82 7.37Q10.98 7.05 9.42 8.07Q7.86 9.1 7.43 10.92Q7 12.73 7.93 14.35Q8.86 15.97 10.65 16.5Q12.44 17.04 14.11 16.2Q15.78 15.36 16.42 13.61Q16.79 12.57 17.5 12.25Q18.2 11.92 19.24 12.29Q21.3 13.05 20.55 15.11Z" fill="currentColor" />
        {/* The brand amber, fixed in both themes (docs/assets/logo.svg). */}
        <path d="M19.88 8.55C19.88 9.6 19.03 10.45 17.98 10.45C16.93 10.45 16.08 9.6 16.08 8.55C16.08 7.5 16.93 6.65 17.98 6.65C19.03 6.65 19.88 7.5 19.88 8.55Z" fill="#c98a00" />
      </svg>
    );
  }
  const Lucide = GLYPHS[name];
  return <Lucide size={size} strokeWidth={1.5} aria-hidden="true" focusable="false" className="shrink-0" />;
}
