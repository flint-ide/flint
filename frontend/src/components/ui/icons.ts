// The app's named icons, each mapped to the Lucide icon with the same meaning.
// Names are a contract (panel specs and extensions pass them as strings), so the
// set stays fixed; only the drawing is Lucide's. Pure data: Icon.tsx renders them.
import {
  ArrowDownUp,
  CircleSmall,
  Cloud,
  Database,
  Files,
  GitBranch,
  GitFork,
  Pencil,
  Plus,
  Puzzle,
  Search,
  Ship,
  ShipWheel,
  Sigma,
  Sparkles,
  SquareCheck,
  SquareKanban,
  SquareTerminal,
  Star,
  TriangleAlert,
  Workflow,
  type LucideIcon,
} from '@flint-ide/ui/icons'

export const ICONS = {
  files: Files, // ▤
  search: Search, // ⌕
  branch: GitBranch, // ⎇
  fork: GitFork, // ⑂
  updown: ArrowDownUp, // ⇅ push / pull
  database: Database, // ⛁
  pencil: Pencil, // ✎
  checkbox: SquareCheck, // ☑
  ship: Ship, // ⛴
  cloud: Cloud, // ☁
  helm: ShipWheel, // ☸
  terminal: SquareTerminal, // ❯_
  sum: Sigma, // ∑
  board: SquareKanban, // the Projects panel and board tab
  workflow: Workflow, // the Workflows panel and run tab
  agents: Sparkles, // ✦ the Agents panel
  puzzle: Puzzle, // extensions, and panels whose icon Flint doesn't know
  // Since extension contract 2 (site/extensions/protocol.md): also for items, tab views and toolbar buttons.
  dot: CircleSmall, // ● filled (Icon.tsx); an item with a severity and no icon
  star: Star, // ★
  plus: Plus, // +
  alert: TriangleAlert, // ⚠
  sparkles: Sparkles, // ✦
} as const satisfies Record<string, LucideIcon>

export type IconName = keyof typeof ICONS

export const isIconName = (name: string): name is IconName => Object.prototype.hasOwnProperty.call(ICONS, name)
