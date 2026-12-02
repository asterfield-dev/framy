// SPDX-License-Identifier: Apache-2.0
package api

import (
	"reflect"
	"testing"

	"github.com/asterfield-dev/framy/internal/jobs"
)

// A run is the jobs of one POST runs: any of their ids finds it, its id is
// its first job's even once that one is deleted, and its seq counts every
// job it had. A job of the site is a run of its own; a draft is none.
func TestGroupRuns(t *testing.T) {
	cli := func(id, seq int64, batch string, deleted bool) State {
		return State{ID: id, Seq: seq, Surface: string(jobs.CLI), Batch: batch, Status: jobs.Running, Deleted: deleted}
	}
	all := []State{
		cli(10, 1, "b1", true),
		cli(11, 2, "b1", false),
		cli(12, 4, "b1", false),
		{ID: 13, Seq: 1, Surface: string(jobs.Site), Batch: "s1", Status: jobs.Done},
		{ID: 14, Seq: 1, Surface: string(jobs.Site), Batch: "s1", Status: jobs.Done},
		{ID: 15, Seq: 1, Surface: string(jobs.DM), Status: jobs.Draft},
		cli(16, 1, "b2", true),
		{ID: 17, Seq: 1, Surface: string(jobs.Site), Status: jobs.Done, Deleted: true},
	}
	got := GroupRuns(all, []int64{10, 12, 13, 15, 16, 17, 99})
	ids := func(r Run) []int64 { return idsOfRun(r) }
	for _, id := range []int64{10, 12} {
		r, ok := got[id]
		if !ok || r.ID != 10 || r.Seq != 7 || !reflect.DeepEqual(ids(r), []int64{11, 12}) {
			t.Errorf("by %d: %+v", id, r)
		}
	}
	if r := got[13]; r.ID != 13 || !reflect.DeepEqual(ids(r), []int64{13}) {
		t.Errorf("a site job: %+v", r)
	}
	for _, id := range []int64{15, 16, 17, 99} {
		if r, ok := got[id]; ok {
			t.Errorf("%d found %+v", id, r)
		}
	}
}

func idsOfRun(r Run) []int64 {
	var out []int64
	for _, s := range r.Jobs {
		out = append(out, s.ID)
	}
	return out
}
