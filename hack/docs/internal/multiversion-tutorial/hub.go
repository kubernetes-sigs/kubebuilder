/*

Copyright 2023 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package multiversion

const hubV1CodeComment = `
/*
Implementing the hub method is pretty easy -- we just have to add an empty
method called ` + "`" + `Hub()` + "`" + `to serve as a
[marker](https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/conversion?tab=doc#Hub).
We could also just put this inline in our cronjob_types.go file.
*/
`

const hubV2CodeComment = `package v2

/*
For imports, we'll need the controller-runtime
[` + "`" + `conversion` + "`" + `](https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/conversion?tab=doc)
package, plus the API version for our hub type (v1), and finally some of the
standard packages.
*/
`

const hubV2CovertTo = `sched := spoke.Spec.Schedule
	scheduleParts := []string{"*", "*", "*", "*", "*"}
	if sched.Minute != nil {
		scheduleParts[0] = string(*sched.Minute)
	}
	if sched.Hour != nil {
		scheduleParts[1] = string(*sched.Hour)
	}
	if sched.DayOfMonth != nil {
		scheduleParts[2] = string(*sched.DayOfMonth)
	}
	if sched.Month != nil {
		scheduleParts[3] = string(*sched.Month)
	}
	if sched.DayOfWeek != nil {
		scheduleParts[4] = string(*sched.DayOfWeek)
	}
	dst.Spec.Schedule = strings.Join(scheduleParts, " ")

	/*
		The rest of the conversion is pretty rote.
	*/
	// ObjectMeta
	dst.ObjectMeta = spoke.ObjectMeta

	// Spec
	dst.Spec.StartingDeadlineSeconds = spoke.Spec.StartingDeadlineSeconds
	dst.Spec.ConcurrencyPolicy = batchv1.ConcurrencyPolicy(spoke.Spec.ConcurrencyPolicy)
	dst.Spec.Suspend = spoke.Spec.Suspend
	dst.Spec.JobTemplate = spoke.Spec.JobTemplate
	dst.Spec.SuccessfulJobsHistoryLimit = spoke.Spec.SuccessfulJobsHistoryLimit
	dst.Spec.FailedJobsHistoryLimit = spoke.Spec.FailedJobsHistoryLimit

	// Status
	dst.Status.Active = spoke.Status.Active
	dst.Status.LastScheduleTime = spoke.Status.LastScheduleTime

	return nil
}
// +kubebuilder:docs-gen:collapse=rote conversion`

const hubV2ConvertFromCode = `schedParts := strings.Split(src.Spec.Schedule, " ")
	if len(schedParts) != 5 {
		return fmt.Errorf("invalid schedule: not a standard 5-field schedule")
	}
	partIfNeeded := func(raw string) *CronField {
		if raw == "*" {
			return nil
		}
		part := CronField(raw)
		return &part
	}
	spoke.Spec.Schedule.Minute = partIfNeeded(schedParts[0])
	spoke.Spec.Schedule.Hour = partIfNeeded(schedParts[1])
	spoke.Spec.Schedule.DayOfMonth = partIfNeeded(schedParts[2])
	spoke.Spec.Schedule.Month = partIfNeeded(schedParts[3])
	spoke.Spec.Schedule.DayOfWeek = partIfNeeded(schedParts[4])

	/*
		The rest of the conversion is pretty rote.
	*/
	// ObjectMeta
	spoke.ObjectMeta = src.ObjectMeta

	// Spec
	spoke.Spec.StartingDeadlineSeconds = src.Spec.StartingDeadlineSeconds
	spoke.Spec.ConcurrencyPolicy = ConcurrencyPolicy(src.Spec.ConcurrencyPolicy)
	spoke.Spec.Suspend = src.Spec.Suspend
	spoke.Spec.JobTemplate = src.Spec.JobTemplate
	spoke.Spec.SuccessfulJobsHistoryLimit = src.Spec.SuccessfulJobsHistoryLimit
	spoke.Spec.FailedJobsHistoryLimit = src.Spec.FailedJobsHistoryLimit

	// Status
	spoke.Status.Active = src.Status.Active
	spoke.Status.LastScheduleTime = src.Status.LastScheduleTime
	
	return nil
}
// +kubebuilder:docs-gen:collapse=rote conversion`
