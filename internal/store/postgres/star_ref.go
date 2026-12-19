package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// wave3-affiliate: bot affiliate programs, connections and referrals. The
// money side lives in star_ref_money.go.

var _ store.StarRefPrograms = (*MessageStore)(nil)

const starRefProgramColumns = `id,bot_user_id,commission_permille,duration_months,start_date,end_date`

func scanStarRefProgram(row pgx.Row) (domain.StarRefProgram, error) {
	var p domain.StarRefProgram
	err := row.Scan(&p.ID, &p.BotUserID, &p.CommissionPermille, &p.DurationMonths, &p.StartDate, &p.EndDate)
	return p, err
}

func latestStarRefProgram(ctx context.Context, db rowQuerier, botID int64, forUpdate bool) (domain.StarRefProgram, bool, error) {
	q := `SELECT ` + starRefProgramColumns + ` FROM star_ref_programs WHERE bot_user_id=$1 ORDER BY id DESC LIMIT 1`
	if forUpdate {
		q += ` FOR UPDATE`
	}
	p, err := scanStarRefProgram(db.QueryRow(ctx, q, botID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarRefProgram{}, false, nil
	}
	if err != nil {
		return domain.StarRefProgram{}, false, err
	}
	return p, true, nil
}

// StarRefProgram returns the bot's latest program.
func (s *MessageStore) StarRefProgram(ctx context.Context, botID int64) (domain.StarRefProgram, bool, error) {
	if botID <= 0 {
		return domain.StarRefProgram{}, false, nil
	}
	return latestStarRefProgram(ctx, s.db, botID, false)
}

// StarRefPrograms returns the latest program of each bot that has one.
func (s *MessageStore) StarRefPrograms(ctx context.Context, botIDs []int64) (map[int64]domain.StarRefProgram, error) {
	out := make(map[int64]domain.StarRefProgram, len(botIDs))
	if len(botIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (bot_user_id) `+starRefProgramColumns+`
FROM star_ref_programs WHERE bot_user_id = ANY($1) ORDER BY bot_user_id, id DESC`, botIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanStarRefProgram(rows)
		if err != nil {
			return nil, err
		}
		out[p.BotUserID] = p
	}
	return out, rows.Err()
}

// UpdateStarRefProgram creates, raises or ends the bot's program. The bot's
// users row is locked first, so two updates of one bot serialize.
func (s *MessageStore) UpdateStarRefProgram(ctx context.Context, botID int64, permille, months, now int) (domain.StarRefProgram, error) {
	if botID <= 0 || now <= 0 {
		return domain.StarRefProgram{}, domain.ErrStarRefProgramInvalid
	}
	var out domain.StarRefProgram
	err := withTx(ctx, s.db, "update star ref program", func(tx pgx.Tx) error {
		if err := lockUsersForUpdate(ctx, tx, botID); err != nil {
			return err
		}
		cur, found, err := latestStarRefProgram(ctx, tx, botID, true)
		if err != nil {
			return err
		}
		if permille == 0 {
			// Ending: the program runs on for StarRefEndDelay.
			if !found || !cur.Visible(now) {
				return domain.ErrStarRefNoProgram
			}
			if cur.EndDate > 0 {
				out = cur
				return nil
			}
			out, err = scanStarRefProgram(tx.QueryRow(ctx, `UPDATE star_ref_programs SET end_date=$2,updated_at=$3
WHERE id=$1 RETURNING `+starRefProgramColumns, cur.ID, now+domain.StarRefEndDelay, now))
			return err
		}
		if found && cur.EndDate > now {
			return domain.ErrStarRefAwaitingEnd
		}
		if !found {
			cur = domain.StarRefProgram{}
		}
		if err := domain.ValidateStarRefProgramChange(cur, permille, months); err != nil {
			return err
		}
		if cur.Open() {
			out, err = scanStarRefProgram(tx.QueryRow(ctx, `UPDATE star_ref_programs
SET commission_permille=$2,duration_months=$3,updated_at=$4 WHERE id=$1 RETURNING `+starRefProgramColumns,
				cur.ID, permille, months, now))
			return err
		}
		out, err = scanStarRefProgram(tx.QueryRow(ctx, `INSERT INTO star_ref_programs
(bot_user_id,commission_permille,duration_months,start_date,end_date,updated_at)
VALUES($1,$2,$3,$4,0,$4) RETURNING `+starRefProgramColumns, botID, permille, months, now))
		return err
	})
	if err != nil {
		return domain.StarRefProgram{}, err
	}
	return out, nil
}

// SuggestedStarRefPrograms lists open programs the affiliate has not joined.
func (s *MessageStore) SuggestedStarRefPrograms(ctx context.Context, affiliate domain.StarRefAffiliate, order domain.StarRefSuggestOrder,
	offset, limit int) ([]domain.StarRefProgram, int, error) {
	if !affiliate.Valid() {
		return nil, 0, domain.ErrStarRefAffiliateInvalid
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > domain.StarRefListLimit {
		limit = domain.StarRefListLimit
	}
	// $1/$2: the affiliate. A bot is never suggested its own program.
	where := `p.end_date=0
  AND NOT ($1 IN ('user','bot') AND p.bot_user_id=$2)
  AND NOT EXISTS (SELECT 1 FROM star_ref_connections c
      WHERE c.affiliate_kind=$1 AND c.affiliate_id=$2 AND c.bot_user_id=p.bot_user_id AND c.program_id=p.id AND NOT c.revoked)`
	var orderBy string
	switch order {
	case domain.StarRefSuggestByRevenue:
		// What the bot earned from users over the last 30 days.
		orderBy = `(SELECT COALESCE(sum(t.amount),0) FROM bot_stars_transactions t
  WHERE t.bot_user_id=p.bot_user_id AND t.amount>0 AND t.reason<>'starref_commission'
    AND t.date > extract(epoch from now())::int - 30*86400) DESC, p.id DESC`
	case domain.StarRefSuggestByDate:
		orderBy = `p.start_date DESC, p.id DESC`
	default:
		orderBy = `p.commission_permille DESC, p.id DESC`
	}
	kind := string(affiliate.Kind)
	var count int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM star_ref_programs p WHERE `+where, kind, affiliate.ID).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, `SELECT p.id,p.bot_user_id,p.commission_permille,p.duration_months,p.start_date,p.end_date
FROM star_ref_programs p WHERE `+where+` ORDER BY `+orderBy+` OFFSET $3 LIMIT $4`, kind, affiliate.ID, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]domain.StarRefProgram, 0, limit)
	for rows.Next() {
		p, err := scanStarRefProgram(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, count, rows.Err()
}

// starRefConnectionSelect reads a connection with its program and stats.
const starRefConnectionSelect = `SELECT c.id,c.code,c.bot_user_id,c.affiliate_kind,c.affiliate_id,c.date,c.revoked,c.revoked_at,
  p.id,p.bot_user_id,p.commission_permille,p.duration_months,p.start_date,p.end_date,
  (SELECT count(*) FROM star_ref_referrals r WHERE r.connection_id=c.id),
  (SELECT COALESCE(sum(m.commission_amount-m.reversed_amount),0)::bigint FROM star_ref_commissions m WHERE m.connection_id=c.id)
FROM star_ref_connections c JOIN star_ref_programs p ON p.id=c.program_id`

func scanStarRefConnection(row pgx.Row) (domain.StarRefConnection, error) {
	var c domain.StarRefConnection
	var kind string
	err := row.Scan(&c.ID, &c.Code, &c.BotUserID, &kind, &c.Affiliate.ID, &c.Date, &c.Revoked, &c.RevokedAt,
		&c.Program.ID, &c.Program.BotUserID, &c.Program.CommissionPermille, &c.Program.DurationMonths,
		&c.Program.StartDate, &c.Program.EndDate, &c.Participants, &c.Revenue)
	c.Affiliate.Kind = domain.StarRefAffiliateKind(kind)
	return c, err
}

func starRefConnectionByCode(ctx context.Context, db rowQuerier, code string) (domain.StarRefConnection, bool, error) {
	c, err := scanStarRefConnection(db.QueryRow(ctx, starRefConnectionSelect+` WHERE c.code=$1`, code))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarRefConnection{}, false, nil
	}
	if err != nil {
		return domain.StarRefConnection{}, false, err
	}
	return c, true, nil
}

func liveStarRefConnection(ctx context.Context, db rowQuerier, affiliate domain.StarRefAffiliate, botID int64) (domain.StarRefConnection, bool, error) {
	c, err := scanStarRefConnection(db.QueryRow(ctx, starRefConnectionSelect+`
WHERE c.affiliate_kind=$1 AND c.affiliate_id=$2 AND c.bot_user_id=$3 AND NOT c.revoked`, string(affiliate.Kind), affiliate.ID, botID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StarRefConnection{}, false, nil
	}
	if err != nil {
		return domain.StarRefConnection{}, false, err
	}
	return c, true, nil
}

// ConnectStarRefBot joins the affiliate to the bot's open program. A live
// connection to an older (ended) program of the same bot is revoked first:
// its link is already invalid, and the new program needs a new link.
func (s *MessageStore) ConnectStarRefBot(ctx context.Context, affiliate domain.StarRefAffiliate, botID int64, code string, now int) (domain.StarRefConnection, error) {
	if !affiliate.Valid() || botID <= 0 || now <= 0 {
		return domain.StarRefConnection{}, domain.ErrStarRefAffiliateInvalid
	}
	if affiliate.Kind != domain.StarRefAffiliateChannel && affiliate.ID == botID {
		return domain.StarRefConnection{}, domain.ErrStarRefAffiliateInvalid
	}
	if !domain.ValidStarRefCode(code) {
		return domain.StarRefConnection{}, domain.ErrStarRefProgramInvalid
	}
	var out domain.StarRefConnection
	err := withTx(ctx, s.db, "connect star ref bot", func(tx pgx.Tx) error {
		program, found, err := latestStarRefProgram(ctx, tx, botID, false)
		if err != nil {
			return err
		}
		if !found || !program.Open() {
			return domain.ErrStarRefNoProgram
		}
		existing, ok, err := liveStarRefConnection(ctx, tx, affiliate, botID)
		if err != nil {
			return err
		}
		if ok && existing.Program.ID == program.ID {
			out = existing
			return nil
		}
		if ok {
			if _, err := tx.Exec(ctx, `UPDATE star_ref_connections SET revoked=true,revoked_at=$2 WHERE id=$1`, existing.ID, now); err != nil {
				return err
			}
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO star_ref_connections(code,bot_user_id,program_id,affiliate_kind,affiliate_id,date)
VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, code, botID, program.ID, string(affiliate.Kind), affiliate.ID, now).Scan(&id); err != nil {
			return err
		}
		out, err = scanStarRefConnection(tx.QueryRow(ctx, starRefConnectionSelect+` WHERE c.id=$1`, id))
		return err
	})
	if isUniqueViolation(err) {
		// A raced connect of the same pair won: answer with its connection.
		// A code collision (practically impossible) reads as not found and
		// is reported so the caller retries with a new code.
		if c, ok, rerr := liveStarRefConnection(ctx, s.db, affiliate, botID); rerr == nil && ok {
			return c, nil
		}
		return domain.StarRefConnection{}, domain.ErrStarRefCodeTaken
	}
	if err != nil {
		return domain.StarRefConnection{}, err
	}
	return out, nil
}

// StarRefConnections lists the affiliate's non-revoked connections, newest
// first. The page continues after (offsetDate, offsetCode).
func (s *MessageStore) StarRefConnections(ctx context.Context, affiliate domain.StarRefAffiliate, offsetDate int, offsetCode string, limit int) ([]domain.StarRefConnection, int, error) {
	if !affiliate.Valid() {
		return nil, 0, domain.ErrStarRefAffiliateInvalid
	}
	if limit <= 0 || limit > domain.StarRefListLimit {
		limit = domain.StarRefListLimit
	}
	kind := string(affiliate.Kind)
	var count int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM star_ref_connections
WHERE affiliate_kind=$1 AND affiliate_id=$2 AND NOT revoked`, kind, affiliate.ID).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, starRefConnectionSelect+`
WHERE c.affiliate_kind=$1 AND c.affiliate_id=$2 AND NOT c.revoked
  AND ($3::int = 0 OR c.date < $3 OR (c.date = $3 AND c.id < COALESCE((SELECT o.id FROM star_ref_connections o WHERE o.code=$4), 0)))
ORDER BY c.date DESC, c.id DESC LIMIT $5`, kind, affiliate.ID, offsetDate, offsetCode, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]domain.StarRefConnection, 0, limit)
	for rows.Next() {
		c, err := scanStarRefConnection(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, count, rows.Err()
}

// StarRefConnectionForBot returns the affiliate's live connection to the bot.
func (s *MessageStore) StarRefConnectionForBot(ctx context.Context, affiliate domain.StarRefAffiliate, botID int64) (domain.StarRefConnection, bool, error) {
	if !affiliate.Valid() || botID <= 0 {
		return domain.StarRefConnection{}, false, nil
	}
	return liveStarRefConnection(ctx, s.db, affiliate, botID)
}

// RevokeStarRefConnection revokes the affiliate's connection. A connection
// that is already revoked answers domain.ErrStarRefHashRevoked (Telegram's
// STARREF_HASH_REVOKED), one of another affiliate ErrStarRefNotFound.
func (s *MessageStore) RevokeStarRefConnection(ctx context.Context, affiliate domain.StarRefAffiliate, code string, now int) (domain.StarRefConnection, error) {
	if !affiliate.Valid() || !domain.ValidStarRefCode(code) {
		return domain.StarRefConnection{}, domain.ErrStarRefNotFound
	}
	tag, err := s.db.Exec(ctx, `UPDATE star_ref_connections SET revoked=true,revoked_at=$4
WHERE code=$1 AND affiliate_kind=$2 AND affiliate_id=$3 AND NOT revoked`, code, string(affiliate.Kind), affiliate.ID, now)
	if err != nil {
		return domain.StarRefConnection{}, err
	}
	c, ok, err := starRefConnectionByCode(ctx, s.db, code)
	if err != nil {
		return domain.StarRefConnection{}, err
	}
	if !ok || c.Affiliate != affiliate {
		return domain.StarRefConnection{}, domain.ErrStarRefNotFound
	}
	if tag.RowsAffected() == 0 {
		return domain.StarRefConnection{}, domain.ErrStarRefHashRevoked
	}
	return c, nil
}

// BindStarRefReferral binds a user who opens the bot through a referral
// link. Telegram credits "the first time they start the mini app after
// following a referral link": a user who already has a chat with the bot is
// not bound, and the first referral wins (a later link changes nothing).
func (s *MessageStore) BindStarRefReferral(ctx context.Context, botID int64, code string, userID int64, now int) (bool, error) {
	if botID <= 0 || userID <= 0 || now <= 0 || !domain.ValidStarRefCode(code) {
		return false, domain.ErrStarRefExpired
	}
	c, ok, err := starRefConnectionByCode(ctx, s.db, code)
	if err != nil {
		return false, err
	}
	if !ok || c.BotUserID != botID || !c.LinkValid() {
		return false, domain.ErrStarRefExpired
	}
	if userID == botID || (c.Affiliate.Kind == domain.StarRefAffiliateUser && c.Affiliate.ID == userID) {
		// No self-referral: the affiliate following its own link.
		return false, nil
	}
	tag, err := s.db.Exec(ctx, `INSERT INTO star_ref_referrals(bot_user_id,user_id,connection_id,date)
SELECT $1,$2,$3,$4
WHERE NOT EXISTS (SELECT 1 FROM dialogs d WHERE d.user_id=$2 AND d.peer_type='user' AND d.peer_id=$1)
ON CONFLICT (bot_user_id,user_id) DO NOTHING`, botID, userID, c.ID, now)
	if err != nil {
		return false, fmt.Errorf("bind star ref referral: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
