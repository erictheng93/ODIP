import { execFileSync } from 'node:child_process'

const commit = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
execFileSync('go', ['test', '-count=1', '-v', './internal/projection'], {
  env: { ...process.env, PLTR_INTEGRATION: '1', PLTR_MODEL: commit },
  stdio: 'inherit',
})
