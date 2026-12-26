package main

import (
	"cmp"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

var ErrPlanEnded = errors.New("your plan has ended. Choose a plan to add photos again")

// Plan is how much a hosted PhotoTin may hold in total. Self-hosted ones have none.
type Plan struct {
	Limit int64 `json:"limit"`
	// KeptUntil is set once the plan has ended. Until then everything can be seen and downloaded.
	KeptUntil string `json:"keptUntil"`
}

// Plan returns nil when there is no plan.
func (l *Library) Plan() (*Plan, error) {
	var plan Plan
	err := l.db.QueryRow(`SELECT value, COALESCE((SELECT value FROM settings WHERE key = 'plan_kept_until'), '')
		FROM settings WHERE key = 'plan_limit'`).Scan(&plan.Limit, &plan.KeptUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &plan, err
}

func (l *Library) SetPlan(plan Plan) error {
	if err := l.set("plan_limit", strconv.FormatInt(plan.Limit, 10)); err != nil {
		return err
	}
	if plan.KeptUntil != "" {
		return l.set("plan_kept_until", plan.KeptUntil)
	}
	_, err := l.db.Exec(`DELETE FROM settings WHERE key = 'plan_kept_until'`)
	return err
}

// planHasRoomFor counts everyone's files together.
func (l *Library) planHasRoomFor(size int64) (bool, error) {
	plan, err := l.Plan()
	if err != nil || plan == nil {
		return err == nil, err
	}
	if plan.KeptUntil != "" {
		return false, ErrPlanEnded
	}
	used, err := l.used()
	if news := l.cloudNews.Load(); l.isPhone && news != nil {
		used = max(used, news.Used)
	}
	return used+size <= plan.Limit, err
}

func (l *Library) used() (used int64, err error) {
	err = l.db.QueryRow(`SELECT COALESCE(sum(size), 0) FROM assets`).Scan(&used)
	return used, err
}

// planCommand is how a hosting service sets the plan: "phototin plan 200" or "phototin plan 200 2027-01-31".
func planCommand(library *Library, args []string) error {
	limit, err := parseLimit(args[0])
	if err != nil || limit == nil {
		return ErrBadLimit
	}
	plan := Plan{Limit: *limit}
	if len(args) > 1 {
		if _, err := time.Parse(time.DateOnly, args[1]); err != nil {
			return errors.New("the date should look like 2027-01-31")
		}
		plan.KeptUntil = args[1]
	}
	return library.SetPlan(plan)
}

// applyPlan makes the storage bar show the plan instead of the disk.
func (l *Library) applyPlan(status *Status) error {
	plan, err := l.Plan()
	if err != nil || plan == nil {
		return err
	}
	used, err := l.used()
	if news := l.cloudNews.Load(); l.isPhone && news != nil {
		used = max(used, news.Used) // with the previews and albums
	}
	status.Plan = plan
	if l.isPhone { // the space on the phone does not matter
		status.Free, status.Total = plan.Limit, plan.Limit
	}
	status.Limit = cmp.Or(status.Limit, &plan.Limit)
	status.Free = max(0, min(status.Free, plan.Limit-used))
	status.Total = min(status.Total, max(plan.Limit, used))
	return err
}
