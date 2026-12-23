import { Alert, Button, Checkbox, Field, FieldLabel, Form, FormActions, Input } from '@flint-ide/ui'
import { useState } from 'react'
import { Database, errorMessage, newConnection, Workspace, type Connection, type Driver } from '../../../api/backend'
import { db } from '../../../wails/models'
import { DRIVERS } from '../lib/drivers'
import { DriverBadge } from '../DriverBadge'
import { useDatabase } from '../store/database'
import { Modal } from '../../../components/layout/Modal'
import { Select } from '../../../components/ui/Select'
import { keyringName } from '../../../lib/platform'

interface Props {
  initial: Connection | null
  onClose: () => void
}

type Status = { kind: 'idle' } | { kind: 'busy'; label: string } | { kind: 'ok'; message: string } | { kind: 'error'; message: string }

const DRIVER_OPTIONS = (Object.keys(DRIVERS) as Driver[]).map((d) => ({ value: d, label: DRIVERS[d].name, icon: <DriverBadge driver={d} /> }))

/** Create / edit a connection profile. Passwords go straight to the OS keychain. */
export function ConnectionForm({ initial, onClose }: Props) {
  const [conn, setConn] = useState<Connection>(() => initial ?? newConnection())
  const [password, setPassword] = useState('')
  const [passwordTouched, setPasswordTouched] = useState(initial === null)
  const [status, setStatus] = useState<Status>({ kind: 'idle' })
  const upsert = useDatabase((s) => s.upsertConnection)

  const update = (patch: Partial<Connection>) => setConn((c) => db.Connection.createFrom({ ...c, ...patch }))
  const busy = status.kind === 'busy'

  const test = async () => {
    setStatus({ kind: 'busy', label: 'Testing…' })
    try {
      await Database.TestConnection(conn, password, passwordTouched)
      setStatus({ kind: 'ok', message: 'Connection OK' })
    } catch (err) {
      setStatus({ kind: 'error', message: errorMessage(err) })
    }
  }

  const save = async () => {
    setStatus({ kind: 'busy', label: 'Saving…' })
    try {
      upsert(await Database.SaveConnection(conn, password, passwordTouched))
      onClose()
    } catch (err) {
      setStatus({ kind: 'error', message: errorMessage(err) })
    }
  }

  const browse = async () => {
    try {
      const path = await Workspace.PickFile('Choose a SQLite database')
      if (path) update({ path })
    } catch (err) {
      setStatus({ kind: 'error', message: errorMessage(err) })
    }
  }

  const driver = DRIVERS[conn.driver as Driver]
  const isFile = conn.driver === 'sqlite'

  return (
    <Modal title={initial ? `Edit ${initial.name}` : 'New connection'} onClose={onClose}>
      <Form
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <Field>
          <FieldLabel>Driver</FieldLabel>
          <Select
            block
            value={conn.driver as Driver}
            options={DRIVER_OPTIONS}
            onChange={(driver) => update({ driver: driver as Connection['driver'], port: 0 })}
          />
        </Field>
        <Input label="Name" value={conn.name} placeholder="prod-analytics" onChange={(e) => update({ name: e.target.value })} />
        {isFile ? (
          <div className="form-row file">
            <div className="grow">
              <Input
                label="Database file"
                value={conn.path ?? ''}
                placeholder="~/projects/app/dev.sqlite3"
                spellCheck={false}
                onChange={(e) => update({ path: e.target.value })}
                required
              />
            </div>
            <Button type="button" variant="plain" onClick={() => void browse()}>Browse…</Button>
          </div>
        ) : (
          <>
            <div className="form-row">
              <div className="grow">
                <Input label="Host" value={conn.host} onChange={(e) => update({ host: e.target.value })} required />
              </div>
              <div className="port">
                <Input
                  label="Port"
                  type="number"
                  value={conn.port || ''}
                  placeholder={String(driver.port(conn.tls))}
                  onChange={(e) => update({ port: Number(e.target.value) || 0 })}
                />
              </div>
            </div>
            <Input
              label="Default database"
              helper="Optional: every database on the server is listed"
              value={conn.database}
              placeholder={driver.database || 'none'}
              onChange={(e) => update({ database: e.target.value })}
            />
            <div className="form-row">
              <div className="grow">
                <Input label="User" value={conn.user} onChange={(e) => update({ user: e.target.value })} required autoComplete="off" />
              </div>
              <div className="grow">
                <Input
                  label="Password"
                  type="password"
                  value={password}
                  placeholder={passwordTouched ? '' : `•••••• (stored in ${keyringName()})`}
                  autoComplete="new-password"
                  onChange={(e) => {
                    setPassword(e.target.value)
                    setPasswordTouched(true)
                  }}
                />
              </div>
            </div>
          </>
        )}
        <div className="form-row checks">
          {!isFile && (
            <Checkbox label="TLS" checked={conn.tls} onCheckedChange={(checked) => update({ tls: checked, tlsInsecure: false, port: 0 })} />
          )}
          {!isFile && conn.tls && (
            <span title="Encrypts without checking the server's certificate: anyone in between can read the traffic. Only for self-signed or private CAs.">
              <Checkbox label="Don't verify certificate (insecure)" checked={conn.tlsInsecure} onCheckedChange={(checked) => update({ tlsInsecure: checked })} />
            </span>
          )}
          <Checkbox label="Read-only" checked={conn.readOnly} onCheckedChange={(checked) => update({ readOnly: checked })} />
        </div>
        {status.kind !== 'idle' && (
          <Alert size="inline" variant={status.kind === 'error' ? 'negative' : status.kind === 'ok' ? 'positive' : 'plain'}>
            {status.kind === 'busy' ? status.label : status.message}
          </Alert>
        )}
        <FormActions align="between">
          <Button type="button" variant="plain" onClick={() => void test()} disabled={busy}>Test</Button>
          <span>
            <Button type="button" variant="plain" onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={busy}>Save</Button>
          </span>
        </FormActions>
      </Form>
    </Modal>
  )
}
