// Local file history (Go: internal/features/localhistory; docs/design/local-history.md):
// earlier versions of a file and the deleted files of a folder, each in a tab.
import { defineFeature } from '../../lib/features'
import { lazyPreload } from '../../lib/lazyPreload'
import { activeFilePath } from '../../store/gitHistory'
import { useWorkspace } from '../../store/workspace'
import { localHistorySettings } from './settings'
import { showDeletedFiles, showHistoryOf, showLocalHistory } from './store'
import { DELETED_VIEW, HISTORY_VIEW } from './versions'

const LocalHistoryView = lazyPreload(() => import('./LocalHistoryView').then((m) => ({ default: m.LocalHistoryView })))
const DeletedFilesView = lazyPreload(() => import('./DeletedFilesView').then((m) => ({ default: m.DeletedFilesView })))
const LocalHistorySection = lazyPreload(() => import('./LocalHistorySection').then((m) => ({ default: m.LocalHistorySection })))

const KEYWORDS = 'local history earlier versions undo recover restore overwritten agent'

export default defineFeature({
  id: 'localhistory',
  settings: [localHistorySettings],
  commands: [
    {
      id: 'localHistory.show', title: 'Show Local History', category: 'Workspace', keywords: KEYWORDS,
      when: () => !!activeFilePath(), run: () => showLocalHistory(),
    },
    {
      id: 'localHistory.deleted', title: 'Show Deleted Files', category: 'Workspace', keywords: `${KEYWORDS} trash removed`,
      when: () => !!useWorkspace.getState().root, run: () => showDeletedFiles(),
    },
  ],
  fileMenu: [{ id: 'localHistory.show', label: 'Show Local History', when: (paths) => paths.length === 1, run: ([path]) => showHistoryOf(path) }],
  settingsPages: [{ id: 'localHistory', label: 'Local History', order: 105, component: LocalHistorySection }],
  tabKinds: [
    { id: HISTORY_VIEW, component: LocalHistoryView, icon: 'history', restore: true },
    { id: DELETED_VIEW, component: DeletedFilesView, icon: 'history', restore: true },
  ],
})
