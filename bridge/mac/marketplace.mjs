// Run after signing and verifying the final ZIP. Only copy reviewable plugin
// files into the marketplace tree, never binaries or a local user profile.
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { runtimeHashes } from '../plugin/runtime.mjs'

const [unpacked, archive, output] = process.argv.slice(2)
const { id, name, version, description, author, type, homepage, keywords } =
  JSON.parse(readFileSync(join(unpacked, 'manifest.json'), 'utf8'))
assert.equal(id, 'asterion-bridge')
const path = 'plugins/' + id
const dir = join(output, path)
mkdirSync(dir, { recursive: true })
for (const file of ['manifest.json', 'main.mjs', 'runtime.mjs', 'panel.html',
  'LICENSE', 'THIRD_PARTY_NOTICES.md', 'Go-LICENSE', 'Go-PATENTS', 'websocket-LICENSE.txt']) {
  copyFileSync(join(unpacked, file), join(dir, file))
}
copyFileSync(new URL('../plugin/README.md', import.meta.url), join(dir, 'README.md'))
const json = (file, obj) => writeFileSync(file, JSON.stringify(obj, null, 2) + '\n')
const zip = readFileSync(archive)
json(join(dir, 'runtime.json'), {
  version, bytes: zip.length, sha256: createHash('sha256').update(zip).digest('hex'),
  files: runtimeHashes(join(unpacked, 'runtime'))
})
json(join(output, 'registry-entry.json'), {
  id, name, version, description, author: { name: author }, homepage, type, tags: keywords,
  repository: 'https://github.com/yetone/alma-plugins', path, downloads: 0, rating: 0, featured: false
})
