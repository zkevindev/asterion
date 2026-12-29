import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { setTimeout as sleep } from 'node:timers/promises'
import { activate } from './plugin/main.mjs'

test('independent services, local-only offers, persistence and disposal', async t => {
  const root = mkdtempSync(join(tmpdir(), 'bridge test '))
  t.after(() => rmSync(root,{recursive:true,force:true}))
  mkdirSync(join(root, 'runtime'))
  writeFileSync(join(root,'panel.html'), '<main/>')
  writeFileSync(join(root,'runtime','asterion-bridge'),`#!/bin/sh
echo '{"Component":"T3 Code","Percent":42,"Link":"private-offer"}'
echo '{"Component":"ready"}'
echo '{"Address":"192.168.1.2:24241"}'
echo '{"Presence":{"records":3,"lastSeen":1798521891342,"connections":0,"token":"private-offer"}}'
while read -r cmd; do
  if test "$cmd" = mirror-on; then
    echo '{"Mirror":"ready","thread":"private-offer"}'
  fi
  if test "$cmd" = pair; then
    echo '{"Address":"192.168.1.2:24241","Link":"private-offer","Until":"2030-01-01"}'
  fi
done
`, {mode:0o700})
  const messages = []
  const commands = new Map()
  const dummy = {dispose(){}}
  let receive
  let query
  const ctx = {
    tools:{register(id,tool){assert.equal(id,'mobile_status');query=tool.execute;return dummy}},
    globalStoragePath:root,extensionPath:root,
    ui:{
      createPanel(){return {...dummy,postMessage(m){messages.push(m)},onMessage(fn){receive=fn;return dummy}}},
      createToolbarButton(){return dummy}
    },
    commands:{register(name,{handler}){commands.set(name,handler);return {dispose(){commands.delete(name)}}}}
  }
  const state = id => commands.get('status')().services[id].phase
  const wait = async (id,phase) => {
    for(let i=0;i<100 && state(id)!==phase;i++) await sleep(20)
    assert.equal(state(id),phase)
  }
  let handle = activate(ctx)
  t.after(async()=>{if(commands.size)await handle.dispose()})
  receive({action:'start',id:'../bad'})
  assert.equal(messages.length,0)
  assert.equal(state('t3'),'off')
  commands.get('start-t3')()
  await wait('t3','on')
  assert(messages.some(m=>m.services.t3.phase==='installing' && m.services.t3.progress.includes('42%')))
  for(let i=0;i<100 && !(await query()).apps[0].pairingRecords;i++) await sleep(10)
  const answer=await query()
  assert.equal(answer.apps[0].pairingRecords,3)
  assert.equal(answer.apps[0].tcpConnections,0)
  assert.equal(answer.apps[1].pairingRecords,null)
  assert(!JSON.stringify(answer).includes('192.168.'))
  assert.equal(commands.get('status')().autoSync,false)
  receive({action:'sync',enabled:true})
  for(let i=0;i<100 && commands.get('status')().services.t3.mirror!=='ready';i++) await sleep(15)
  assert.equal(commands.get('status')().services.t3.mirror,'ready')
  receive({action:'pair',id:'t3'})
  await wait('t3','on')
  assert(!JSON.stringify(messages).includes('private-offer'))
  assert.equal(state('orca'),'off')
  receive({action:'start',id:'orca'})
  await wait('orca','on')
  receive({action:'stop',id:'t3'})
  await wait('t3','off')
  await handle.dispose()
  assert.equal(commands.size,0)
  handle=activate(ctx)
  assert.equal(commands.get('status')().autoSync,true)
  commands.get('disable-sync')()
  assert.equal(commands.get('status')().autoSync,false)
  await wait('orca','on')
  assert.equal(state('t3'),'off')
  await handle.dispose()
})
