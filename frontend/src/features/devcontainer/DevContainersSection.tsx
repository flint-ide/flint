import { Button } from '@flint-ide/ui'
import { Row, TextField } from '../../components/settings/fields'
import { useSettings } from '../../store/settings'
import { BrowserOpenURL } from '../../wails/runtime'
import { validProgram, type DevContainerSettings } from './settings'

const CLI_PAGE = 'https://github.com/devcontainers/cli'

/** Settings ▸ Dev Containers: the programs Flint drives. */
export function DevContainersSection() {
  const saved = useSettings((s) => s.settings.devContainers)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<DevContainerSettings>) => update((s) => ({ devContainers: { ...s.devContainers, ...change } }))
  return (
    <section>
      <h2>Dev Containers</h2>
      <p className="muted settings-note">
        A project with a devcontainer.json can run its tools in the container it describes. Start it from the status bar: Flint starts none by itself
        and shows first what the configuration runs on this computer. Each value is a name on your PATH or an absolute path.
      </p>
      <Row label="Dev Container CLI" hint="Empty: devcontainer on your PATH. Install it with npm install -g @devcontainers/cli.">
        <TextField value={saved.cli} valid={validProgram} onCommit={(cli) => set({ cli: cli.trim() })} />
      </Row>
      <Row label="" hint="The official command line of the Dev Containers specification.">
        <Button variant="plain" size="sm" onClick={() => BrowserOpenURL(CLI_PAGE)}>
          About the CLI…
        </Button>
      </Row>
      <Row label="Docker" hint="Empty: docker on your PATH. podman works too where the CLI supports it.">
        <TextField value={saved.docker} valid={validProgram} onCommit={(docker) => set({ docker: docker.trim() })} />
      </Row>
    </section>
  )
}
