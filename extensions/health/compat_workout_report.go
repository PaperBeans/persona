package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/nwverse/persona-extensions/extensions/health/internal/strength"
)

type compatWorkoutReportRequest struct {
	WorkoutID string `json:"workout_id"`
	Locale    string `json:"locale"`
}

type compatWorkoutReportResponse struct {
	Found    bool   `json:"found"`
	Prompt   string `json:"prompt"`
	StartDay string `json:"start_day"`
}

// compatWorkoutReport generates the model prompt for one scheduled workout
// report. It reads plugin-owned workout/receipt data only; the Manager schedules
// the task and sends the prompt, and never falls back to legacy tables.
func (svc *service) compatWorkoutReport(w http.ResponseWriter, r *http.Request) {
	lang := svc.compatLanguage(r)
	var req compatWorkoutReportRequest
	if err := compatDecodeJSON(r, w, 1<<16, &req, true, true); err != nil {
		compatWriteError(w, http.StatusBadRequest, "invalid_params", compatMessage(lang, "compat.error.entry"))
		return
	}
	if req.WorkoutID == "" {
		compatWriteError(w, http.StatusBadRequest, "invalid_params", "workout_id is required")
		return
	}
	st := svc.currentStrength()
	if st == nil {
		compatWriteError(w, http.StatusServiceUnavailable, "internal", compatMessage(lang, "compat.error.unavailable"))
		return
	}
	ctx := r.Context()
	workout, _, err := st.Workout(ctx, strength.WorkoutID(req.WorkoutID))
	if err != nil {
		if errors.Is(err, strength.ErrNotFound) {
			compatWriteJSON(w, http.StatusOK, compatWorkoutReportResponse{Found: false})
			return
		}
		compatWriteError(w, http.StatusServiceUnavailable, "internal", compatMessage(lang, "compat.error.unavailable"))
		return
	}
	if workout == nil {
		compatWriteJSON(w, http.StatusOK, compatWorkoutReportResponse{Found: false})
		return
	}
	report, err := st.Report(ctx, strength.ReportQuery{WorkoutID: strength.WorkoutID(req.WorkoutID)})
	if err != nil {
		compatWriteError(w, http.StatusServiceUnavailable, "internal", compatMessage(lang, "compat.error.unavailable"))
		return
	}
	startDay := workout.Start.In(st.Location()).Format("2006-01-02")
	data, _ := json.Marshal(report)
	prompt := fmt.Sprintf(
		"Write a concise workout report for the owner from the committed strength data below. "+
			"Workout %s started on %s. Summarize exercises, sets, reps and volume; note personal bests "+
			"only when the data shows them. Do not invent sets, weights or medical advice. "+
			"Reply in the owner's language.\n\nWorkout aggregates: %s",
		workout.ID, startDay, string(data),
	)
	compatWriteJSON(w, http.StatusOK, compatWorkoutReportResponse{
		Found: true, Prompt: prompt, StartDay: startDay,
	})
}
