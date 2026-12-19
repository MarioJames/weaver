package kernel

import (
	"testing"
)

func TestOverviewMissionBoardAggregatesWorkersAndAcceptance(t *testing.T) {
	f := newFixture(t)
	m := f.mission()
	ids := f.submit(m,
		PackageInput{Key: "p1", Title: "Pack 1", Instruction: "do 1", Intelligence: 5, Worker: "alpha"},
		PackageInput{Key: "p2", Title: "Pack 2", Instruction: "do 2", Intelligence: 5, Worker: "beta"},
		PackageInput{Key: "p3", Title: "Pack 3", Instruction: "do 3", Intelligence: 5, Worker: "alpha"},
	)

	// Return p1 once, then accept it; accept p2 on first try; leave p3 running.
	f.succeed(ids["p1"], 1, "first draft")
	if _, err := f.k.Verdict(ids["p1"], "return", "please polish"); err != nil {
		t.Fatal(err)
	}
	f.succeed(ids["p1"], 2, "polished")
	if _, err := f.k.Verdict(ids["p1"], "accept", "good"); err != nil {
		t.Fatal(err)
	}
	f.succeed(ids["p2"], 1, "clean")
	if _, err := f.k.Verdict(ids["p2"], "accept", "good"); err != nil {
		t.Fatal(err)
	}

	ov, err := f.k.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.MissionBoard) != 1 {
		t.Fatalf("expected 1 mission in board, got %+v", ov.MissionBoard)
	}
	item := ov.MissionBoard[0]
	if item.ID != m || item.RunningCount != 1 || item.TotalPackages != 3 || item.AcceptedCount != 2 {
		t.Fatalf("unexpected mission board counts: %+v", item)
	}
	if len(item.RunningWorkers) != 1 || item.RunningWorkers[0].Worker != "alpha" || item.RunningWorkers[0].Count != 1 {
		t.Fatalf("unexpected running workers: %+v", item.RunningWorkers)
	}
	if item.TotalAttempts != 4 || len(item.UsedWorkers) != 2 || item.UsedWorkers[0].Worker != "alpha" || item.UsedWorkers[0].Count != 3 || item.UsedWorkers[1].Worker != "beta" || item.UsedWorkers[1].Count != 1 {
		t.Fatalf("unexpected used workers: %+v", item.UsedWorkers)
	}
	// p1 returned(1) + p1 accepted(1) + p2 accepted(1) => 2 accepted out of 3 decided.
	if item.DecidedCount != 3 || item.AcceptedTrials != 2 {
		t.Fatalf("unexpected acceptance stats: decided=%d accepted=%d", item.DecidedCount, item.AcceptedTrials)
	}
}
