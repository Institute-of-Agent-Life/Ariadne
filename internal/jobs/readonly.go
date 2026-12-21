package jobs

import (
	"errors"
	"reflect"
)

// CheckRunReceipt requires both the exited projection and its separately
// published receipt. Merely finding receipt.json is not a terminal state.
func (j *Job) CheckRunReceipt(request, run, digest string, receipt *Receipt) error {
	if !j.Executed {
		return errors.New("job.executed")
	}
	if j.Waiting != "" {
		return errors.New("job.waiting")
	}
	for _, key := range []string{"plan", "command", "execution", "artifacts"} {
		if j.Evidence[key] != "present" {
			return errors.New("job.evidence." + key)
		}
	}
	if j.UsageConflict {
		return errors.New("job.usage_conflict")
	}
	if j.Schema != "ariadne.job/v1" || j.ID != ID(request) || j.RequestID != request || j.Kind != "run" || j.ReuseFrom != "" ||
		j.Exec != "exited" || j.Outcome != "succeeded" ||
		receipt == nil || receipt.JobID != j.ID || receipt.Run != run || receipt.RunSHA256 != digest ||
		receipt.Outcome != "succeeded" || receipt.Reason != "" || !reflect.DeepEqual(receipt, j.Receipt) {
		return ErrUnverified
	}
	return nil
}
