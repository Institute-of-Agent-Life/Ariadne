import type { Job, Task } from '../src/desk'

export const job = (over: Partial<Job> = {}): Job => ({
  job_id: 'job-1', request_id: 'r', task_id: 'agent-1', kind: 'model_turn', executor: 'fp', exec: 'started', outcome: '',
  waiting: null, stop_requested: false, cost_state: 'reserved', cost: 0, pausable: false, background: false, risk: null, ...over
})
export const task = (over: Partial<Task> = {}): Task => ({
  task: { task_id: 'agent-1', study: 't01', synthetic: true, branch: 'base', selection: '', goal: '核对产品月', channel: 'local', by: '研究者' },
  agent: {
    spec: { kind: 'task', base_run: 'r1', fields: { Key: 'comment_id', Account: 'account', Text: 'text', Label: 'label', Relations: ['unit'] },
      limits: { turns: 8 } },
    stopped: false, turns: [], inputs: [], evidence: [], usage: { settled: 3, held: 2, unverified: 0 }
  },
  delegation: null, state: { state: 'running' }, paused: false, background: false, takeover: null, jobs: [job()], ...over
})
