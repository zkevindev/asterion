// Orca Mobile displays an update wall if the headless host lacks this bundle.
import { readFileSync } from 'node:fs'
import { resolve, sep } from 'node:path'
import { createHash } from 'node:crypto'
import { brotliDecompressSync } from 'node:zlib'
import assert from 'node:assert/strict'

const out = resolve(process.argv[2])
const bundle = resolve(out, 'mobile-web')
const meta = JSON.parse(readFileSync(resolve(out, 'package.json')))
const manifest = JSON.parse(readFileSync(resolve(bundle, 'manifest.json')))
assert(meta.version && manifest.desktopVersion === meta.version, 'Orca server and mobile workspace versions differ')
assert(manifest.schemaVersion === 1 && manifest.pageVersion >= 1, 'Unsupported mobile workspace')
assert(manifest.assets.some(a => a.path === manifest.entrypoint), 'No mobile entrypoint')
for (const asset of [...manifest.assets, ...manifest.catalogs]) {
  const path = resolve(bundle, asset.path)
  assert(path.startsWith(bundle + sep))
  const data = readFileSync(asset.brotliByteLength ? path + '.br' : path)
  if (asset.brotliByteLength) assert.equal(data.length, asset.brotliByteLength, path)
  const raw = asset.brotliByteLength ? brotliDecompressSync(data) : data
  assert.equal(raw.length, asset.byteLength, path)
  assert.equal(createHash('sha256').update(raw).digest('hex'), asset.sha256, path)
}
console.log('Orca', meta.version, 'verified', manifest.assets.length, 'assets and', manifest.catalogs.length, 'catalogs')
