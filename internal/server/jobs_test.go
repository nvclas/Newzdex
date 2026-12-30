package server

import (
	"testing"

	"newzdex/internal/scan"
	"newzdex/internal/store"
)

func TestJobsAreControlledByAdminsOnly(t *testing.T) {
	f := start(t)
	admin := f.admin()
	admin.api("POST", "/jobs/backfill/pause", pauseInput{Minutes: 60}, 204)
	admin.api("POST", "/jobs/backfill/pause", nil, 204)
	admin.api("POST", "/jobs/backfill/resume", nil, 204)
	admin.api("POST", "/jobs/backfill/start", scan.Limits{Headers: 1000}, 204)
	admin.api("POST", "/jobs/live/start", nil, 204)
	admin.api("POST", "/jobs/backfill/start", scan.Limits{Days: -1}, 400)
	admin.api("POST", "/jobs/quatsch/start", nil, 404)
	if jobs := admin.api("GET", "/status", nil, 200)["jobs"].([]any); len(jobs) != 4 {
		t.Errorf("%v", jobs)
	}
	user, _ := f.user("bert")
	user.api("POST", "/jobs/backfill/pause", nil, 403)
	user.api("GET", "/posters", nil, 403)
}

func TestPlaybackHook(t *testing.T) {
	f := start(t)
	f.admin()
	player := f.withKey(1, false) // a search key is enough
	for _, step := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"source": "Wohnzimmer", "active": true}, 1},
		{map[string]any{"source": "Kitchen", "event": "PlaybackStart"}, 2},
		{map[string]any{"source": "Kitchen", "event": "PlaybackStop"}, 1},
		{map[string]any{"source": "Wohnzimmer", "event": "pause"}, 0},
		{map[string]any{"source": "Wohnzimmer", "event": "resume", "minutes": 5}, 1},
		{map[string]any{"source": "Wohnzimmer", "active": false}, 0},
		{map[string]any{"source": "Wohnzimmer", "event": "ItemAdded"}, 0},
		{map[string]any{"source": "Wohnzimmer", "event": "playback.unpause"}, 1},
	} {
		player.api("POST", "/playback", step.body, 204)
		if got := f.scanner.Playbacks(); len(got) != step.want {
			t.Errorf("after %v: %q", step.body, got)
		}
	}
	player.api("POST", "/playback", map[string]any{"source": "x"}, 400)
	player.api("POST", "/jobs/backfill/pause", nil, 403)
	_, user := f.user("bert")
	f.withKey(user.ID, false).api("POST", "/playback", map[string]any{"active": true}, 403)
}

func TestJobAndMetadataSettings(t *testing.T) {
	f := start(t)
	admin := f.admin()
	jobs := f.store.Settings().Jobs
	jobs.BackfillFrom, jobs.BackfillUntil = "22:00", "06:00"
	admin.api("PUT", "/settings/jobs", jobs, 204)
	if f.store.Settings().Jobs != jobs {
		t.Errorf("%+v", f.store.Settings().Jobs)
	}
	for _, change := range []func(*store.Jobs){
		func(j *store.Jobs) { j.BackfillUntil = "" }, func(j *store.Jobs) { j.BackfillFrom = "25:00" }, func(j *store.Jobs) { j.Live.Minutes = -1 },
	} {
		wrong := jobs
		change(&wrong)
		admin.api("PUT", "/settings/jobs", wrong, 400)
	}
	admin.api("PUT", "/settings/metadata", store.Metadata{Enabled: true, TMDBKey: "secret"}, 204)
	admin.api("PUT", "/settings/metadata", store.Metadata{Enabled: true}, 204) // empty means unchanged
	view := admin.api("GET", "/settings", nil, 200)["metadata"].(map[string]any)
	if view["has_tmdb_key"] != true || view["tmdb_key"] != nil || f.store.Settings().Metadata.TMDBKey != "secret" {
		t.Errorf("%v", view)
	}
}

func TestGroupsHaveTheirOwnLimits(t *testing.T) {
	f := start(t)
	admin := f.admin()
	admin.api("POST", "/groups", store.GroupChoice{Name: "alt.binaries.test", Enabled: true, BackfillDays: 3}, 204)
	admin.api("PUT", "/groups/alt.binaries.test", store.GroupChoice{Enabled: true, BackfillDays: 9, BackfillHeaders: 5000}, 204)
	admin.api("PUT", "/groups/alt.binaries.test", store.GroupChoice{BackfillHeaders: -1}, 400)
	groups, err := f.store.Groups()
	f.check(err)
	if g := groups[0]; g.BackfillDays != 9 || g.BackfillHeaders != 5000 || !g.Enabled {
		t.Errorf("%+v", g)
	}

	// all at once, what is missing stays as it is
	admin.api("POST", "/groups", store.GroupChoice{Name: "alt.binaries.other", BackfillDays: 7}, 204)
	admin.api("PUT", "/groups", map[string]any{"backfill_days": -1}, 400)
	admin.api("PUT", "/groups", map[string]any{"backfill_days": 7000}, 204)
	groups, err = f.store.Groups()
	f.check(err)
	for i, headers := range []int64{0, 5000} {
		if g := groups[i]; g.BackfillDays != 7000 || g.BackfillHeaders != headers || !g.Enabled {
			t.Errorf("%+v", g)
		}
	}
	admin.api("PUT", "/groups", map[string]any{"backfill_headers": 0}, 204)
	groups, err = f.store.Groups()
	f.check(err)
	if g := groups[1]; g.BackfillDays != 7000 || g.BackfillHeaders != 0 {
		t.Errorf("%+v", g)
	}
}
