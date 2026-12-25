// The codes of the core in the words of a researcher. One that is not listed is
// shown as it is, because a wrong word would be worse.
const words: Record<string, string> = {
  // work
  model_turn: '模型回合', tool_call: '工具调用', preview: '预览', run: '派生运行', assist: '编程助手', yuki: 'Yuki 委派', risk: '独立复核', library_search: '文献检索',
  describe_run: '读取运行', describe_unit: '读取产品月', propose: '提出方案', request_run: '请求试跑', contrast: '与基准对照', note: '记录说明',
  // results
  succeeded: '已完成', failed: '失败', stopped: '已停止', abandoned: '未执行，已放弃', blocked: '已拦截', running: '进行中',
  unverified: '待核实', cancelled: '已取消', requested: '已请求', refused: '被拒绝', present: '有证据', missing: '缺证据', unknown: '未知',
  // why an assistant's result is limited or was not taken
  code_only: '只交了代码，没有运行结果', no_change: '没有改动', model_not_reported: '助手没有说明实际用了哪个模型',
  model_differs: '实际模型与设置的不同', model_withheld: '模型名称含受限内容，已隐去', usage_incomplete: '用量不完整',
  restricted_text: '含受限内容，未接收', credential: '含凭据，未接收', reserved_name: '文件名被保留，未接收', name_withheld: '文件名含受限内容，已隐去',
  unreadable: '文件读不到', still_changing: '结束时文件还在变，未接收', process_in_copy: '还有进程在使用副本', process_check_failed: '无法确认进程都已结束',
  group_alive: '还有子进程没有结束', log_withheld: '日志含受限内容，已隐去', log_truncated: '日志太长，已截断', log_failed: '日志没有完整保存',
  not_started: '没有启动', exit_nonzero: '异常退出', killed: '被强制结束', timeout: '超时', change_refused: '改动超出允许范围，未接收',
  // what Yuki reported
  reply: '有回复', silent: '静默结束', withdrawn: '已撤回', reply_without_work: '有回复，但没有执行工作', turn_failed: '回合失败',
  work_failed: '工作失败', work_cancelled: '工作已取消', work_state_unknown: '工作状态不明', response_invalid: '回应无法核对', not_found: '执行方查无此请求',
  operation_absent: '没有执行回执', artifact_absent: '没有产物', artifact_missing: '产物找不到', artifact_mismatch: '产物与摘要不符'
}
export const plain = (code?: string) => words[code ?? ''] ?? code ?? ''
