// The feature modules (lib/features.ts): adding a feature is a directory here
// and one line in this list. Its Go half is listed in features.go at the
// repository root.
import type { FeatureModule } from '../lib/features'
import projects from './projects'
import database from './database'
import devcontainer from './devcontainer'
import extensions from './extensions'
import agentblame from './agentblame'
import instructions from './instructions'
import localhistory from './localhistory'
import rewind from './rewind'
import todo from './todo'
import update from './update'
import workflows from './workflows'

export const FEATURES: readonly FeatureModule[] = [database, todo, localhistory, agentblame, rewind, instructions, update, extensions, projects, workflows, devcontainer]
