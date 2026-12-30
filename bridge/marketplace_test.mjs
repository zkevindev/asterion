import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { setTimeout as sleep } from 'node:timers/promises'
import { activate } from './plugin/main.mjs'
import { runtimeHashes, runtimeSource } from './plugin/runtime.mjs'

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'market test '))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const pkg = join(root, 'asterion-bridge')
  const runtime = join(pkg, 'runtime')
  mkdirSync(runtime, { recursive: true })
  writeFileSync(join(runtime, 'asterion-bridge'), `#!/bin/sh
echo '{"Address":"192.168.1.2:24241"}'
cat >/dev/null
`, { mode: 0o700 })
  writeFileSync(join(runtime, 'asterion-pair'), 'fixture', { mode: 0o700 })
  writeFileSync(join(runtime, 'check_mobile.mjs'), 'fixture')
  const path = join(root, 'fixture.zip')
  execFileSync('/usr/bin/ditto', ['-c', '-k', '--norsrc', '--keepParent', pkg, path])
  const zip = readFileSync(path)
  const spec = {
    version: '1.2.3', bytes: zip.length, files: runtimeHashes(runtime),
    sha256: createHash('sha256').update(zip).digest('hex')
  }
  const storage = join(root, 'storage')
  mkdirSync(storage)
  writeFileSync(join(root, 'manifest.json'), JSON.stringify({ version: spec.version }))
  writeFileSync(join(root, 'panel.html'), '<main/>')
  const pin = () => writeFileSync(join(root, 'runtime.json'), JSON.stringify(spec))
  pin()
  const dummy = { dispose() {} }
  let receive, handle
  const commands = new Map()
  const ctx = {
    globalStoragePath: storage, extensionPath: root,
    tools: { register() { return dummy } },
    commands: { register(id, { handler }) { commands.set(id, handler); return dummy } },
    ui: {
      createPanel() { return { ...dummy, show() {}, postMessage() {}, onMessage(fn) { receive = fn; return dummy } } },
      createToolbarButton() { return dummy }
    }
  }
  const snapshot = () => commands.get('status')()
  const wait = async (id, phase) => {
    for (let i = 0; i < 150 && snapshot().services[id].phase !== phase; i++) await sleep(20)
    const state = snapshot().services[id]
    assert.equal(state.phase, phase, state.error)
  }
  t.after(async () => handle?.dispose())
  return {
    zip, spec, storage, pin, snapshot, wait, commands, dir: runtimeSource(ctx).dir,
    send: (action, id = 't3') => receive({ action, id }),
    open() { handle = activate(ctx); return handle }
  }
}

test('marketplace requires consent, shares downloads and repairs damaged cache', async t => {
  const f = fixture(t)
  const request = t.mock.method(globalThis, 'fetch', async () => new Response(f.zip))
  writeFileSync(join(f.storage, 't3.enabled'), '1')
  const first = f.open()
  f.commands.get('start-t3')()
  assert.equal(f.snapshot().setup.needsDownload, true)
  assert.equal(request.mock.callCount(), 0)
  f.send('install-start')
  f.send('install-start', 'orca')
  f.send('stop', 'orca')
  await f.wait('t3', 'on')
  await f.wait('orca', 'off')
  assert.equal(request.mock.callCount(), 1)
  assert.equal(f.snapshot().setup.needsDownload, false)
  await first.dispose()
  const second = f.open()
  await f.wait('t3', 'on')
  assert.equal(request.mock.callCount(), 1)
  await second.dispose()
  writeFileSync(join(f.dir, 'asterion-pair'), 'damaged')
  f.open()
  assert.equal(f.snapshot().setup.needsDownload, true)
  f.send('install-start')
  f.send('install-start', 'orca')
  await f.wait('t3', 'on')
  await f.wait('orca', 'on')
  assert.equal(request.mock.callCount(), 2)
  assert.deepEqual(runtimeHashes(f.dir), f.spec.files)
})

test('rejects wrong ZIP length, checksum and runtime before launching, allows retry', async t => {
  const f = fixture(t)
  let data
  t.mock.method(globalThis, 'fetch', async () => new Response(data))
  const handle = f.open()
  for (data of [f.zip.subarray(1), Buffer.alloc(f.zip.length), Buffer.alloc(f.zip.length + 1)]) {
    f.send('install-start')
    await f.wait('t3', 'off')
    assert.match(f.snapshot().services.t3.error, /校验|大小/)
    assert.deepEqual(readdirSync(f.storage), [])
  }
  data = f.zip
  f.send('install-start')
  await f.wait('t3', 'on')
  await handle.dispose()
  f.spec.files['check_mobile.mjs'] = '0'.repeat(64)
  f.pin()
  f.open()
  f.send('install-start')
  await f.wait('t3', 'off')
  assert.match(f.snapshot().services.t3.error, /运行文件校验/)
  assert(!readdirSync(f.storage).some(name => name.includes('.tmp-')))
})

test('cancellation and disposal abort pending fetch, bad metadata fails closed', async t => {
  const f = fixture(t)
  const signals = []
  t.mock.method(globalThis, 'fetch', (url, { signal }) => new Promise((resolve, reject) => {
    signals.push(signal)
    signal.addEventListener('abort', () => reject(signal.reason), { once: true })
  }))
  const handle = f.open()
  f.send('install-start')
  f.send('stop')
  await f.wait('t3', 'off')
  assert(signals[0].aborted)
  f.send('install-start')
  await handle.dispose()
  assert(signals[1].aborted)
  f.spec.version = '2.0.0'
  f.pin()
  f.open()
  f.send('install-start')
  assert.match(f.snapshot().setup.error, /清单/)
  assert.equal(signals.length, 2)
})
