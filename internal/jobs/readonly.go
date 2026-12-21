package jobs

import "reflect"

// CheckRunReceipt requires both the exited projection and its separately
// published receipt. Merely finding receipt.json is not a terminal state.
func (j *Job) CheckRunReceipt(request, run, digest string, receipt *Receipt) error {
	if j.Schema != "ariadne.job/v1" || j.ID != ID(request) || j.RequestID != request || j.Kind != "run" || j.ReuseFrom != "" ||
		j.Exec != "exited" || j.Outcome != "succeeded" || j.Evidence["artifacts"] != "present" ||
		receipt == nil || receipt.JobID != j.ID || receipt.Run != run || receipt.RunSHA256 != digest ||
		receipt.Outcome != "succeeded" || receipt.Reason != "" || !reflect.DeepEqual(receipt, j.Receipt) {
		return ErrUnverified
	}
	return nil
}
