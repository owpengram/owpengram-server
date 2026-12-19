package bots

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave3-affiliate: the "Affiliate Program" page of the BotFather menu. It
// opens, raises and ends the bot's program with preset terms; Telegram apps
// offer custom terms on the bot's own edit screen (bots.updateStarRefProgram).

const (
	bfAffiliate       = "sa"   // Affiliate Program page
	bfAffiliateSet    = "sas"  // :<permille>:<months> (0 months = forever)
	bfAffiliateEnd    = "sae"  // ask before ending
	bfAffiliateEndYes = "saey" // end the program
)

func init() {
	botFatherBotActions[bfAffiliate] = 1
	botFatherBotActions[bfAffiliateSet] = 3
	botFatherBotActions[bfAffiliateEnd] = 1
	botFatherBotActions[bfAffiliateEndYes] = 1
}

// botFatherStarRefPresets are the terms the page offers.
var botFatherStarRefPresets = []struct{ permille, months int }{
	{50, 12}, {100, 12}, {200, 12},
	{100, 0}, {200, 0}, {300, 0},
}

func botFatherStarRefTerms(permille, months int) string {
	share := strconv.Itoa(permille/10) + "%"
	if permille%10 != 0 {
		share = fmt.Sprintf("%.1f%%", float64(permille)/10)
	}
	switch months {
	case 0:
		return share + " · forever"
	case 1:
		return share + " · 1 month"
	default:
		return share + " · " + strconv.Itoa(months) + " months"
	}
}

// botFatherAffiliateTap handles every affiliate action of the menu.
func (s *Service) botFatherAffiliateTap(ctx context.Context, bot ownedBot, action string, args []string) (domain.BotCallbackAnswer, botReply, bool) {
	toast := func(text string) (domain.BotCallbackAnswer, botReply, bool) {
		return domain.BotCallbackAnswer{Message: text}, botReply{}, false
	}
	refs := s.starRefMenuPrograms() // wave4-misc
	if refs == nil {
		return toast(botFatherNotAvailableText)
	}
	botID := bot.user.ID
	now := int(s.now().Unix())
	program, _, err := refs.StarRefProgram(ctx, botID)
	if err != nil {
		s.log.Error("botfather menu: load affiliate program", zap.Int64("bot_user_id", botID), zap.Error(err))
		return toast(botFatherInternalText)
	}
	switch action {
	case bfAffiliateEnd:
		if !program.Open() {
			return domain.BotCallbackAnswer{}, botFatherAffiliatePage(bot, program, now), true
		}
		return domain.BotCallbackAnswer{}, botFatherAffiliateEndPage(bot), true
	case bfAffiliateSet, bfAffiliateEndYes:
		permille, months := 0, 0
		if action == bfAffiliateSet {
			p, err1 := strconv.Atoi(args[1])
			m, err2 := strconv.Atoi(args[2])
			if err1 != nil || err2 != nil || p <= 0 {
				return toast(serviceBotMenuStaleText)
			}
			permille, months = p, m
		}
		updated, err := refs.UpdateStarRefProgram(ctx, botID, permille, months, now)
		switch {
		case err == nil:
			program = updated
		case errors.Is(err, domain.ErrStarRefPermilleTooLow), errors.Is(err, domain.ErrStarRefDurationTooShort):
			return toast("A running program can only get better terms. End it first to start over.")
		case errors.Is(err, domain.ErrStarRefAwaitingEnd):
			return toast("The program is ending. You can start a new one once it has ended.")
		case errors.Is(err, domain.ErrStarRefNoProgram):
			// Ending what is not running: just show the page.
		case errors.Is(err, domain.ErrStarRefPermilleInvalid), errors.Is(err, domain.ErrStarRefDurationInvalid):
			return toast(serviceBotMenuStaleText)
		default:
			s.log.Error("botfather menu: update affiliate program", zap.Int64("bot_user_id", botID), zap.Error(err))
			return toast(botFatherInternalText)
		}
	}
	return domain.BotCallbackAnswer{}, botFatherAffiliatePage(bot, program, now), true
}

func botFatherAffiliatePage(bot ownedBot, program domain.StarRefProgram, now int) botReply {
	id := bot.user.ID
	var t menuText
	var rows [][]domain.MarkupButton
	offer := func(better func(permille, months int) bool) {
		var row []domain.MarkupButton
		for _, p := range botFatherStarRefPresets {
			if !better(p.permille, p.months) {
				continue
			}
			row = append(row, bfButton(botFatherStarRefTerms(p.permille, p.months),
				bfData(bfAffiliateSet, id, strconv.Itoa(p.permille), strconv.Itoa(p.months))))
			if len(row) == 3 {
				rows = append(rows, row)
				row = nil
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	switch {
	case program.ID != 0 && program.Open():
		t.plain("The affiliate program of ")
		botFatherBotName(&t, bot)
		t.plain(" is ")
		t.bold("running")
		t.plain(": ")
		t.bold(botFatherStarRefTerms(program.CommissionPermille, program.DurationMonths))
		t.plain(".\n\nAffiliates get this share of every payment the users they bring make to the bot. You can improve the terms; to lower them, end the program and start a new one.")
		offer(func(permille, months int) bool {
			return domain.ValidateStarRefProgramChange(program, permille, months) == nil &&
				(permille != program.CommissionPermille || months != program.DurationMonths)
		})
		rows = append(rows, bfRow(bfButton("End program", bfData(bfAffiliateEnd, id))))
	case program.ID != 0 && program.Visible(now):
		t.plain("The affiliate program of ")
		botFatherBotName(&t, bot)
		t.plain(" is ending on ")
		t.bold(time.Unix(int64(program.EndDate), 0).UTC().Format("2 Jan 2006 15:04 UTC"))
		t.plain(". Affiliates can no longer join; users they already brought keep earning them commissions for the program's duration.")
	default:
		t.plain("Reward other users, bots and channels for bringing new users to ")
		botFatherBotName(&t, bot)
		t.plain(".\n\nChoose the share of each payment affiliates get, and for how long after a user joins:")
		offer(func(int, int) bool { return true })
	}
	rows = append(rows, botFatherBackToSettings(id))
	return t.reply(menuKeyboard(rows...))
}

func botFatherAffiliateEndPage(bot ownedBot) botReply {
	id := bot.user.ID
	var t menuText
	t.plain("End the affiliate program of ")
	botFatherBotName(&t, bot)
	t.plain("?\n\nIn 24 hours affiliate links stop working and nobody can join. Users already brought by affiliates keep earning them commissions for the program's duration. You cannot start a new program until this one has ended.")
	return t.reply(menuKeyboard(
		bfRow(bfButton("Yes, end the program", bfData(bfAffiliateEndYes, id))),
		bfRow(bfButton("Nope, nevermind", bfData(bfAffiliate, id))),
	))
}
