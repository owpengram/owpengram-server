package domain

import "time"

// BotAPIRequestStat is one aggregated counter of Bot API gateway responses:
// how many times a bot called Method on Day and got Status back, with the
// error marker (empty on success). BotUserID is 0 for requests whose token
// did not authenticate.
type BotAPIRequestStat struct {
	Day       time.Time
	BotUserID int64
	Method    string
	Status    int
	Error     string
	Count     int64
	LastAt    time.Time
}

// BotAPIRequestStatsRetention is how long per-day request counters are kept.
const BotAPIRequestStatsRetention = 90 * 24 * time.Hour
