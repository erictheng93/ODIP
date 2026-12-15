// Run against a fresh local fixture. This deliberately changes clock and ERP state.
import assert from 'node:assert/strict'

async function call(path, body, method=body?'POST':'GET'){
  const response=await fetch('http://127.0.0.1:28090/'+path,{
    method, body:JSON.stringify(body), headers:{'Content-Type':'application/json'}
  })
  assert.equal(response.status,200)
  const data=await response.text()
  if(data)return JSON.parse(data)
}

assert.equal((await call('state')).erp.Calls,0)
await call('advance',{Minutes:40})
assert.equal((await call('state')).deadline,'due_soon')
await call('advance',{Minutes:1})
assert.equal((await call('state')).deadline,'overdue')
const cmd={Key:'A9',Order:'W-1001',Version:41,Line:'L1',Quantity:2}
await call('faults',{DropReply:true},'PUT')
await assert.rejects(call('complete',cmd),TypeError)
const receipt=await call('receipts/A9')
assert.equal(receipt.Transaction,'TX-9')
assert.equal(receipt.Draft,'F9')
await call('faults',{},'PUT')
assert.deepEqual(await call('complete',cmd),receipt)
const {erp}=await call('state')
assert.equal(erp.OnHand,8)
assert.equal(erp.Calls,2)
console.log('T13 boundary and lost-reply replay verified')
