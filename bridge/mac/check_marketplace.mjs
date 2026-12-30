// Simulate a fresh marketplace install from exactly the files going to the PR.
// Use the local release as the HTTP body. No tag or GitHub credentials needed.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { pathToFileURL } from 'node:url'

const [market, zip] = process.argv.slice(2)
const entry = JSON.parse(readFileSync(join(market, 'registry-entry.json')))
const extensionPath = join(market, entry.path)
assert(!existsSync(join(extensionPath, 'runtime')))
const { activate } = await import(pathToFileURL(join(extensionPath, 'main.mjs')))
assert.equal(typeof activate, 'function')
const { runtimeSource, installedRuntime, installRuntime } = await import(pathToFileURL(join(extensionPath, 'runtime.mjs')))
const globalStoragePath = mkdtempSync(join(tmpdir(), 'asterion market '))
try {
  const source = runtimeSource({ extensionPath, globalStoragePath })
  assert.equal(source.error, undefined)
  assert.equal(entry.version, source.spec.version)
  assert.equal(installedRuntime(source), undefined)
  globalThis.fetch = async url => {
    assert.equal(url, 'https://github.com/zkevindev/asterion/releases/download/v' + entry.version +
      '/Asterion-Bridge-v' + entry.version + '-macos-arm64.zip')
    return new Response(readFileSync(zip))
  }
  const dir = await installRuntime(source, new AbortController().signal, () => {})
  assert.equal(installedRuntime(source), dir)
  execFileSync(join(dir, 'asterion-bridge'), ['--help'], { stdio: 'pipe' })
  execFileSync(join(dir, 'asterion-pair'), ['--check'], {
    input: JSON.stringify({ link: 'test', name: 'Orca', expires: 4102444800 })
  })
  console.log('Marketplace installation verified:', entry.id, entry.version)
} finally {
  rmSync(globalStoragePath, { recursive: true, force: true })
}
