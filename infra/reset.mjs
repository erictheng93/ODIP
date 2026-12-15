import { execFileSync } from 'node:child_process'
import { readFileSync, mkdirSync, copyFileSync, writeFileSync } from 'node:fs'
import assert from 'node:assert/strict'
import { setTimeout as sleep } from 'node:timers/promises'

function run(bin,args,options={}) {
  return execFileSync(bin,args,{encoding:'utf8',stdio:['pipe','pipe','inherit'],...options}).trim()
}
const compose=(...args)=>run('docker',['compose',...args])
const db=(sql)=>run('docker',['compose','exec','-T','db','psql','-U','postgres','-d','ops','-Atq','-v','ON_ERROR_STOP=1'],{input:sql})
const exe=process.platform==='win32'?'.exe':''
const fga=(run('go',['env','GOBIN']) || run('go',['env','GOPATH'])+'/bin')+'/fga'+exe
const model=['--file','contracts/authz.fga']
assert.equal(JSON.parse(run(fga,['model','validate',...model])).is_valid,true)
const schema=JSON.parse(run(fga,['model','transform',...model]))
mkdirSync('.local',{recursive:true})
copyFileSync('infra/Dockerfile','.local/Dockerfile')
run('go',['build','-o','.local/simulator','./cmd/simulator'],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}})
const goose='.tools/goose'+exe
run('go',['build','-tags','no_clickhouse no_mssql no_mysql no_sqlite3 no_ydb no_vertica no_libsql','-o',goose,'github.com/pressly/goose/v3/cmd/goose'])
compose('build','simulator')
compose('up','-d','--force-recreate','--renew-anon-volumes','--wait')
function migrate(direction){
  run(goose,['-dir','db/migrations','postgres','postgres://postgres:localonly@127.0.0.1:25432/ops?sslmode=disable',direction])
}
assert.equal(db("select count(*) from pg_tables where schemaname='public'"),'0')
migrate('up')
migrate('down')
assert.equal(db("select count(*) from pg_tables where schemaname='public' and tablename <> 'goose_db_version'"),'0')
migrate('up')
db(readFileSync('tests/fixtures/reset.sql'))
assert.equal(db("select count(*) from object_current where display_key='W-1001' and revision=17 and base_version='41' and due_at='2026-12-15 10:30+08'"),'3')
assert.equal(db("select (on_hand-base_qty)::int from stock_bucket join reservation using(tenant_id,bucket_id)"),'7')

async function ready(url){
  for(let i=0;i<180;i++){
    try { if((await fetch(url,{signal:AbortSignal.timeout(2000)})).ok)return } catch {}
    await sleep(500)
  }
  throw Error(url+' unavailable')
}
await ready('http://127.0.0.1:29000/')
const s3=(path,...args)=>run('curl',['-fsS','http://127.0.0.1:29000/evidence'+path,...args])
s3('','-X','PUT')
s3('/demo/A/D8','-X','PUT','--data-binary','D8')
assert.equal(s3('/demo/A/D8'),'D8')

const api='http://127.0.0.1:28080'
await ready(api+'/healthz')
async function post(path,data){
  const res=await fetch(api+path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)})
  if(!res.ok)throw Error(await res.text())
  return res.json()
}
const {id}=await post('/stores',{name:'pltr'})
const store='/stores/'+id
const {authorization_model_id}=await post(store+'/authorization-models',schema)
const tuple_keys=JSON.parse(readFileSync('tests/fixtures/authz.yaml','utf8'))
await post(store+'/write',{authorization_model_id,writes:{tuple_keys}})
for(const [name,site,allowed] of [['T7','demo-A',true],['M1','demo-A',true],['M1','demo-B',false],['other-M1','demo-A',false],['M1','other-A',false],['wall','demo-A',false],['U1','demo-A',false]]){
  const tuple_key={user:'user:'+name,relation:'can_view',object:'work_order:'+site+'-W-1001'}
  assert.equal((await post(store+'/check',{authorization_model_id,tuple_key})).allowed,allowed,name+' '+site)
}
writeFileSync('.local/store.json',JSON.stringify({id,authorization_model_id}))
const state=await (await fetch('http://127.0.0.1:28090/state')).json()
assert.equal(state.now,'2026-12-15T09:50:00+08:00')
assert.equal(state.deadline,'due_soon')
assert.equal(state.erp.Calls,0)
console.log('Baseline verified',id,state)
