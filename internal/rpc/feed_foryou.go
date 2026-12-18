package rpc

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// For You (feed.getForYou): recommendations ranked per request from the
// public broadcast channels of this server.
//
// A batch is ranked from recent posts by freshness, reach and reactions, the
// account's interest categories (matched against the channel's title and
// description), its channel affinity (likes, "not interested", opened posts)
// and a small per-session jitter, then diversified so one channel cannot fill
// a batch. A scroll session never repeats a post; a refresh (pull, or a batch
// asked after ForYouSessionIdleSeconds) starts a new session in which posts
// served before only rank lower. A search (query) ranks the matching posts
// without touching the session.
//
// The session and the served log belong to the device (the account's
// permanent auth key, which a rotating PFS temp key resolves to), so an
// account signed in on two devices scrolls two independent feeds; the
// account-wide signals above stay shared.

const (
	forYouFreshHalfLifeHours  = 36.0
	forYouSearchHalfLifeHours = 30 * 24.0
	forYouMaxPerChannel       = 2
	// forYouInterestPickerIndex is where the interest picker is inserted in
	// the first batch of a session when the account has not answered it.
	forYouInterestPickerIndex = 3

	feedLikeAffinity    = 2.0
	feedDislikeAffinity = -3.0
	// feedEventAffinityCap bounds what one reportFeedEvents call adds to a
	// single channel.
	feedEventAffinityCap = 2.0
)

func (r *Router) onFeedGetForYou(ctx context.Context, req *tg.FeedGetForYouRequest) (*tg.FeedForYouFeed, error) {
	out := &tg.FeedForYouFeed{Items: []tg.FeedItemClass{}, Chats: []tg.ChatClass{}, Users: []tg.UserClass{}}
	if req == nil {
		return out, nil
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if r.deps.Feed == nil {
		return out, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = domain.DefaultForYouLimit
	}
	if limit > domain.MaxForYouLimit {
		limit = domain.MaxForYouLimit
	}
	query := ""
	if q, ok := req.GetQuery(); ok {
		query = truncateRunes(strings.TrimSpace(q), domain.MaxForYouQueryLength)
	}
	search := query != ""
	now := int(r.clock.Now().Unix())

	since := now - domain.ForYouWindowSeconds
	if search {
		since = now - domain.ForYouSearchWindowSeconds
	}
	candidates, err := r.deps.Feed.ListForYouCandidates(ctx, userID, domain.ForYouCandidatesRequest{
		Since:         since,
		Query:         query,
		MaxChannels:   domain.MaxForYouCandidateChannels,
		PerChannel:    domain.MaxForYouPostsPerChannel,
		MinMembers:    domain.ForYouMinChannelMembers,
		CreatedBefore: now - domain.ForYouMinChannelAgeSeconds,
	})
	if err != nil {
		r.logFeedError("for you candidates", err)
		return nil, internalErr()
	}
	interests, interestsSet, err := r.deps.Feed.GetFeedInterests(ctx, userID)
	if err != nil {
		r.logFeedError("for you interests", err)
		return nil, internalErr()
	}
	storedAffinity, err := r.deps.Feed.ListFeedChannelAffinity(ctx, userID)
	if err != nil {
		r.logFeedError("for you affinity", err)
		return nil, internalErr()
	}

	in := forYouRankInput{
		now:        now,
		userID:     userID,
		search:     search,
		limit:      limit,
		candidates: candidates,
		interests:  interests,
		affinity:   make(map[int64]float64, len(storedAffinity)),
	}
	for channelID, a := range storedAffinity {
		in.affinity[channelID] = domain.DecayedFeedAffinity(a, now)
	}
	newSession := false
	device := forYouDevice(ctx)
	if !search {
		served, err := r.deps.Feed.ListForYouServed(ctx, userID, device, now-domain.ForYouServedRetentionSeconds)
		if err != nil {
			r.logFeedError("for you served", err)
			return nil, internalErr()
		}
		in.sessionID, newSession = forYouSession(req.Refresh, served, now)
		in.sessionServed = make(map[domain.FeedPostKey]bool)
		in.earlierServed = make(map[domain.FeedPostKey]bool)
		in.sessionChannelCount = make(map[int64]int)
		for _, item := range served {
			if !newSession && item.SessionID == in.sessionID {
				in.sessionServed[item.Key] = true
				in.sessionChannelCount[item.Key.ChannelID]++
			} else {
				in.earlierServed[item.Key] = true
			}
		}
	}

	picks := rankForYou(in)
	if len(picks) > 0 {
		history, err := r.deps.Feed.ListFeedPostsByPicks(ctx, userID, picks)
		if err != nil {
			r.logFeedError("for you posts", err)
			return nil, internalErr()
		}
		feedChannels := history.Channels
		feedChannelIDs := make([]int64, 0, len(feedChannels))
		for _, ch := range feedChannels {
			feedChannelIDs = append(feedChannelIDs, ch.ID)
		}
		history = r.enrichChannelHistory(ctx, userID, history)
		r.maybeEnqueueExpiredChannelWebPageResolves(userID, history.Messages)
		var servedKeys []domain.FeedPostKey
		out.Items, servedKeys = forYouItems(userID, picks, history.Messages)
		out.Users = tgUsersForViewer(userID, history.Users)
		out.Chats = r.feedChats(ctx, userID, feedChannels, feedChannelIDs, history.Channels)
		r.applyPeerReadModels(ctx, userID, out.Users, out.Chats)
		if !search && len(servedKeys) > 0 {
			if err := r.deps.Feed.RecordForYouServed(ctx, userID, device, in.sessionID, servedKeys, now); err != nil {
				r.logFeedError("for you record served", err)
			}
		}
	}
	if len(out.Items) > 0 {
		out.SetRecommendationID(randomNonZeroInt64())
		if !search && newSession && !interestsSet {
			at := min(forYouInterestPickerIndex, len(out.Items))
			out.Items = append(out.Items[:at], append([]tg.FeedItemClass{&tg.FeedItemInterestCategories{}}, out.Items[at:]...)...)
		}
	}
	return out, nil
}

// forYouDevice returns the device the For You session is kept for: the
// business auth key id, i.e. the permanent key a bound temp key resolves to
// (temp keys rotate; the permanent key lives as long as the authorization).
// 0 (one shared session per account) when the context carries no key.
func forYouDevice(ctx context.Context) int64 {
	id, _ := businessAuthKeyIDFrom(ctx)
	return id
}

// forYouSession returns the session a batch belongs to: the latest served
// session unless the client refreshes or the scroll went idle.
func forYouSession(refresh bool, served []domain.ForYouServed, now int) (int64, bool) {
	if !refresh && len(served) > 0 && served[0].SessionID != 0 && now-served[0].ServedAt <= domain.ForYouSessionIdleSeconds {
		return served[0].SessionID, false
	}
	return randomNonZeroInt64(), true
}

// forYouItems turns the picks into feed items in rank order: an album becomes
// one feedItemMessageGroup. It also returns every served post key.
func forYouItems(userID int64, picks []domain.ForYouPick, messages []domain.ChannelMessage) ([]tg.FeedItemClass, []domain.FeedPostKey) {
	byKey := make(map[domain.FeedPostKey]domain.ChannelMessage, len(messages))
	albums := make(map[[2]int64][]domain.ChannelMessage)
	for _, msg := range messages {
		byKey[domain.FeedPostKey{ChannelID: msg.ChannelID, MsgID: msg.ID}] = msg
		if msg.GroupedID != 0 {
			key := [2]int64{msg.ChannelID, msg.GroupedID}
			albums[key] = append(albums[key], msg)
		}
	}
	items := make([]tg.FeedItemClass, 0, len(picks))
	keys := make([]domain.FeedPostKey, 0, len(messages))
	for _, pick := range picks {
		var group []domain.ChannelMessage
		if pick.GroupedID != 0 {
			group = albums[[2]int64{pick.ChannelID, pick.GroupedID}]
			sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
		}
		if len(group) == 0 {
			if msg, ok := byKey[domain.FeedPostKey{ChannelID: pick.ChannelID, MsgID: pick.MsgID}]; ok {
				group = []domain.ChannelMessage{msg}
			}
		}
		converted := make([]tg.MessageClass, 0, len(group))
		for _, msg := range group {
			if item := tgChannelMessage(userID, msg); item != nil {
				converted = append(converted, item)
				keys = append(keys, domain.FeedPostKey{ChannelID: msg.ChannelID, MsgID: msg.ID})
			}
		}
		switch len(converted) {
		case 0:
		case 1:
			items = append(items, &tg.FeedItemMessage{Message: converted[0]})
		default:
			items = append(items, &tg.FeedItemMessageGroup{Messages: converted})
		}
	}
	return items, keys
}

// --- ranking ---

type forYouRankInput struct {
	now        int
	userID     int64
	sessionID  int64
	search     bool
	limit      int
	candidates domain.ForYouCandidates
	interests  []int
	// affinity is decayed to now.
	affinity            map[int64]float64
	sessionServed       map[domain.FeedPostKey]bool
	earlierServed       map[domain.FeedPostKey]bool
	sessionChannelCount map[int64]int
}

// forYouUnit is one recommendable item: a single post or a whole album.
type forYouUnit struct {
	pick   domain.ForYouPick
	keys   []domain.FeedPostKey
	date   int
	views  int
	reacts int
	media  bool
	text   int
	score  float64
	// qualifies: the post (any part of an album) passes the For You quality
	// gates.
	qualifies bool
}

func forYouUnits(posts []domain.ForYouCandidate) []*forYouUnit {
	units := make([]*forYouUnit, 0, len(posts))
	albums := make(map[[2]int64]*forYouUnit)
	for _, p := range posts {
		key := domain.FeedPostKey{ChannelID: p.ChannelID, MsgID: p.MsgID}
		if p.GroupedID != 0 {
			if u, ok := albums[[2]int64{p.ChannelID, p.GroupedID}]; ok {
				u.keys = append(u.keys, key)
				if p.MsgID < u.pick.MsgID {
					u.pick.MsgID = p.MsgID
				}
				u.date = max(u.date, p.Date)
				u.views = max(u.views, p.Views)
				u.reacts += p.Reactions
				u.media = u.media || p.HasMedia
				u.text = max(u.text, p.TextLength)
				u.qualifies = u.qualifies || domain.ForYouPostQualifies(p.MediaClass, p.Text)
				continue
			}
		}
		u := &forYouUnit{
			pick:   domain.ForYouPick{ChannelID: p.ChannelID, MsgID: p.MsgID, GroupedID: p.GroupedID},
			keys:   []domain.FeedPostKey{key},
			date:   p.Date,
			views:  p.Views,
			reacts: p.Reactions,
			media:  p.HasMedia,
			text:   p.TextLength,

			qualifies: domain.ForYouPostQualifies(p.MediaClass, p.Text),
		}
		if p.GroupedID != 0 {
			albums[[2]int64{p.ChannelID, p.GroupedID}] = u
		}
		units = append(units, u)
	}
	return units
}

// rankForYou scores the candidates and picks a diversified batch.
func rankForYou(in forYouRankInput) []domain.ForYouPick {
	if in.limit <= 0 || len(in.candidates.Posts) == 0 {
		return nil
	}
	selected := make(map[int]bool, len(in.interests))
	for _, id := range in.interests {
		selected[id] = true
	}
	channelCats := make(map[int64]map[int]bool, len(in.candidates.Channels))
	for id, ch := range in.candidates.Channels {
		channelCats[id] = classifyFeedChannel(ch)
	}

	units := forYouUnits(in.candidates.Posts)
	pool := units[:0]
	for _, u := range units {
		if !u.qualifies || !domain.ForYouTitleQualifies(in.candidates.Channels[u.pick.ChannelID].Title) {
			continue
		}
		if in.servedIn(in.sessionServed, u) {
			continue
		}
		u.score = in.score(u, in.candidates.Channels[u.pick.ChannelID], channelCats[u.pick.ChannelID], selected)
		if u.score > 0 {
			pool = append(pool, u)
		}
	}
	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].score != pool[j].score {
			return pool[i].score > pool[j].score
		}
		if pool[i].date != pool[j].date {
			return pool[i].date > pool[j].date
		}
		if pool[i].pick.ChannelID != pool[j].pick.ChannelID {
			return pool[i].pick.ChannelID < pool[j].pick.ChannelID
		}
		return pool[i].pick.MsgID > pool[j].pick.MsgID
	})

	// Greedy diversification: each post already taken from a channel (in this
	// batch, or earlier in the session) lowers that channel's next post.
	batchCount := make(map[int64]int)
	taken := make([]bool, len(pool))
	picks := make([]domain.ForYouPick, 0, in.limit)
	for len(picks) < in.limit {
		best, bestScore := -1, 0.0
		for i, u := range pool {
			if taken[i] {
				continue
			}
			c := batchCount[u.pick.ChannelID]
			if c >= forYouMaxPerChannel {
				continue
			}
			effective := u.score * math.Pow(0.55, float64(c)) * math.Pow(0.85, float64(in.sessionChannelCount[u.pick.ChannelID]))
			if best < 0 || effective > bestScore {
				best, bestScore = i, effective
			}
			if c == 0 && in.sessionChannelCount[u.pick.ChannelID] == 0 {
				// pool is sorted by raw score: nothing later can beat an
				// unpenalized post.
				break
			}
		}
		if best < 0 {
			break
		}
		taken[best] = true
		batchCount[pool[best].pick.ChannelID]++
		picks = append(picks, pool[best].pick)
	}
	return picks
}

func (in forYouRankInput) servedIn(set map[domain.FeedPostKey]bool, u *forYouUnit) bool {
	if len(set) == 0 {
		return false
	}
	for _, k := range u.keys {
		if set[k] {
			return true
		}
	}
	return false
}

func (in forYouRankInput) score(u *forYouUnit, ch domain.ForYouChannel, cats map[int]bool, selected map[int]bool) float64 {
	ageHours := math.Max(0, float64(in.now-u.date)/3600)
	halfLife := forYouFreshHalfLifeHours
	if in.search {
		halfLife = forYouSearchHalfLifeHours
	}
	score := math.Pow(0.5, ageHours/halfLife)

	views, reacts := float64(u.views), float64(u.reacts)
	score *= 1 + 0.4*math.Log1p(views) + 1.2*math.Log1p(reacts)
	// Reactions relative to reach: a post that moved its readers beats one
	// that was merely seen.
	score *= 1 + math.Min(1, 20*reacts/(views+50))

	switch {
	case u.media:
		score *= 1.2
	case u.text < 20:
		score *= 0.6
	}

	if len(selected) > 0 {
		matched := false
		for id := range cats {
			if selected[id] {
				matched = true
				break
			}
		}
		if matched {
			score *= 1.8
		} else {
			score *= 0.75
		}
	}

	if a := in.affinity[u.pick.ChannelID]; a != 0 {
		score *= math.Min(4, math.Max(0.05, math.Exp(0.35*a)))
	}
	if in.search {
		return score
	}
	if ch.Following {
		// Followed channels already fill the Added tab.
		score *= 0.7
	}
	if in.servedIn(in.earlierServed, u) {
		score *= 0.12
	}
	return score * forYouJitter(in.userID, in.sessionID, u.pick)
}

// forYouJitter is a stable per-session factor in [0.85, 1.15] so equal posts
// do not always come in the same order.
func forYouJitter(userID, sessionID int64, pick domain.ForYouPick) float64 {
	h := fnv.New64a()
	var buf [8]byte
	for _, v := range []int64{userID, sessionID, pick.ChannelID, int64(pick.MsgID)} {
		binary.LittleEndian.PutUint64(buf[:], uint64(v))
		_, _ = h.Write(buf[:])
	}
	return 0.85 + 0.3*float64(h.Sum64()%10000)/10000
}

// --- interest categories ---

type feedInterestCategoryDef struct {
	ID    int
	Emoji string
	// Titles by language (en is the fallback).
	Titles map[string]string
	// Keywords are lower-case word prefixes matched against the channel's
	// title, username and description; a leading '=' asks for the whole word
	// (short or ambiguous stems: "=кот" must not match "который").
	Keywords []string
}

// feedInterestCatalog is the server's interest category list. IDs are
// stored per account: never renumber them.
var feedInterestCatalog = []feedInterestCategoryDef{
	{ID: 1, Emoji: "📰", Titles: map[string]string{"en": "News", "uk": "Новини", "ru": "Новости"},
		Keywords: []string{"news", "новин", "новост", "події", "событ", "breaking", "headline", "daily", "щоденн", "ежедневн"}},
	{ID: 2, Emoji: "💻", Titles: map[string]string{"en": "Technology", "uk": "Технології", "ru": "Технологии"},
		Keywords: []string{"tech", "техн", "=it", "айті", "software", "програм", "code", "coding", "developer", "=dev", "розроб", "разраб", "linux", "android", "iphone", "apple", "gadget", "гаджет", "=ai", "=ші", "нейро", "neural", "gpt", "llm", "hardware", "залізо", "железо"}},
	{ID: 3, Emoji: "🔬", Titles: map[string]string{"en": "Science", "uk": "Наука", "ru": "Наука"},
		Keywords: []string{"science", "наук", "physics", "фізик", "физик", "space", "космос", "astro", "астро", "biolog", "біолог", "chemi", "хімі", "хими", "research", "дослідж", "исследов"}},
	{ID: 4, Emoji: "💼", Titles: map[string]string{"en": "Business & Finance", "uk": "Бізнес і фінанси", "ru": "Бизнес и финансы"},
		Keywords: []string{"business", "бізнес", "бизнес", "financ", "фінанс", "финанс", "invest", "інвест", "инвест", "economy", "економ", "эконом", "market", "ринок", "рынок", "stock", "startup", "стартап", "money", "гроші", "деньги"}},
	{ID: 5, Emoji: "🪙", Titles: map[string]string{"en": "Crypto", "uk": "Крипто", "ru": "Крипто"},
		Keywords: []string{"crypto", "крипт", "bitcoin", "біткоїн", "биткоин", "btc", "=eth", "ethereum", "blockchain", "блокчейн", "=ton", "defi", "nft", "web3"}},
	{ID: 6, Emoji: "⚽", Titles: map[string]string{"en": "Sports", "uk": "Спорт", "ru": "Спорт"},
		Keywords: []string{"sport", "спорт", "football", "футбол", "soccer", "basketball", "баскетбол", "hockey", "хокей", "хоккей", "tennis", "теніс", "теннис", "=box", "boxing", "бокс", "ufc", "mma", "f1", "formula", "nba", "uefa"}},
	{ID: 7, Emoji: "🎮", Titles: map[string]string{"en": "Gaming", "uk": "Ігри", "ru": "Игры"},
		Keywords: []string{"game", "gaming", "gamer", "=гра", "games", "ігр", "игр", "геймер", "steam", "playstation", "xbox", "nintendo", "esport", "кіберспорт", "киберспорт", "minecraft", "dota", "cs2"}},
	{ID: 8, Emoji: "🎬", Titles: map[string]string{"en": "Movies & TV", "uk": "Кіно і серіали", "ru": "Кино и сериалы"},
		Keywords: []string{"movie", "film", "фільм", "фильм", "кіно", "кино", "cinema", "серіал", "сериал", "series", "netflix", "anime", "аніме", "аниме", "=tv"}},
	{ID: 9, Emoji: "🎵", Titles: map[string]string{"en": "Music", "uk": "Музика", "ru": "Музыка"},
		Keywords: []string{"music", "музик", "музык", "song", "пісн", "песн", "album", "альбом", "=rap", "=реп", "=рэп", "=rock", "=рок", "=dj", "beats", "=біт", "біти", "playlist", "плейлист", "concert", "концерт"}},
	{ID: 10, Emoji: "🎨", Titles: map[string]string{"en": "Art & Design", "uk": "Мистецтво і дизайн", "ru": "Искусство и дизайн"},
		Keywords: []string{"=art", "arts", "artist", "мистецт", "искусств", "design", "дизайн", "draw", "малюн", "рисун", "illustrat", "ілюстр", "иллюстр", "photo", "фото", "painting", "живопис", "architect", "архітект", "архитект"}},
	{ID: 11, Emoji: "📚", Titles: map[string]string{"en": "Books", "uk": "Книги", "ru": "Книги"},
		Keywords: []string{"book", "книг", "literat", "літерат", "литерат", "reading", "читан", "чтени", "poetry", "поезі", "поэз", "writer", "письменн"}},
	{ID: 12, Emoji: "🎓", Titles: map[string]string{"en": "Education", "uk": "Освіта", "ru": "Образование"},
		Keywords: []string{"educat", "освіт", "образован", "learn", "навчан", "обучен", "course", "курс", "school", "школ", "universit", "університет", "университет", "english", "англ", "language", "=мова", "язык", "lesson", "урок"}},
	{ID: 13, Emoji: "✈️", Titles: map[string]string{"en": "Travel", "uk": "Подорожі", "ru": "Путешествия"},
		Keywords: []string{"travel", "подорож", "путешеств", "trip", "=tour", "touris", "=тур", "туризм", "турист", "відпочин", "отдых", "hotel", "готел", "отел", "flight", "авіа", "авиа"}},
	{ID: 14, Emoji: "🍳", Titles: map[string]string{"en": "Food", "uk": "Їжа", "ru": "Еда"},
		Keywords: []string{"food", "їж", "еда", "recipe", "рецепт", "cook", "кулінар", "кулинар", "готуван", "готовк", "kitchen", "кухн", "restaurant", "ресторан", "coffee", "=кава", "кав'ярн", "кофе", "bake", "випіч", "выпечк"}},
	{ID: 15, Emoji: "💪", Titles: map[string]string{"en": "Health & Fitness", "uk": "Здоров'я і фітнес", "ru": "Здоровье и фитнес"},
		Keywords: []string{"health", "здоров", "fitness", "фітнес", "фитнес", "gym", "спортзал", "workout", "тренуван", "трениров", "diet", "дієт", "диет", "yoga", "йог", "medic", "медиц", "медич", "psycholog", "психолог"}},
	{ID: 16, Emoji: "😂", Titles: map[string]string{"en": "Humor", "uk": "Гумор", "ru": "Юмор"},
		Keywords: []string{"humor", "humour", "гумор", "юмор", "meme", "=мем", "меми", "мемы", "мемас", "funny", "смішн", "смешн", "joke", "жарт", "шутк", "приколи", "прикол", "=lol", "comedy", "комеді", "комеди"}},
	{ID: 17, Emoji: "🏛", Titles: map[string]string{"en": "Politics", "uk": "Політика", "ru": "Политика"},
		Keywords: []string{"politic", "політи", "полити", "government", "уряд", "правительств", "election", "вибор", "выбор", "parliament", "парламент", "=рада", "=war", "warfare", "війн", "войн", "geopolit", "геополіт", "геополит"}},
	{ID: 18, Emoji: "🚗", Titles: map[string]string{"en": "Cars", "uk": "Авто", "ru": "Авто"},
		Keywords: []string{"=car", "cars", "=auto", "automobil", "=авто", "автомоб", "машин", "motor", "мото", "tesla", "bmw", "drive", "драйв", "garage", "гараж"}},
	{ID: 19, Emoji: "👗", Titles: map[string]string{"en": "Fashion & Beauty", "uk": "Мода і краса", "ru": "Мода и красота"},
		Keywords: []string{"fashion", "=мода", "модн", "style", "стиль", "beauty", "=краса", "красот", "makeup", "макіяж", "макияж", "outfit", "одяг", "одежд", "cosmetic", "косметик"}},
	{ID: 20, Emoji: "🐾", Titles: map[string]string{"en": "Animals", "uk": "Тварини", "ru": "Животные"},
		Keywords: []string{"animal", "тварин", "животн", "=pet", "=cat", "cats", "=кот", "коти", "коты", "=кіт", "кошк", "кошен", "=dog", "dogs", "собак", "=пес", "pets", "zoo", "зоо", "wildlife", "природ", "nature"}},
}

func feedInterestCategoryKnown(id int) bool {
	for _, def := range feedInterestCatalog {
		if def.ID == id {
			return true
		}
	}
	return false
}

// classifyFeedChannel returns the interest categories whose keywords prefix a
// word of the channel's title, username or description.
func classifyFeedChannel(ch domain.ForYouChannel) map[int]bool {
	words := feedWords(ch.Title + " " + ch.Username + " " + ch.About)
	out := make(map[int]bool)
	if len(words) == 0 {
		return out
	}
	for _, def := range feedInterestCatalog {
	match:
		for _, kw := range def.Keywords {
			exact := strings.HasPrefix(kw, "=")
			kw = strings.TrimPrefix(kw, "=")
			for _, w := range words {
				if w == kw || (!exact && strings.HasPrefix(w, kw)) {
					out[def.ID] = true
					break match
				}
			}
		}
	}
	return out
}

// feedWords splits text into unique lower-case words (a username splits on
// '_').
func feedWords(text string) []string {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	})
	seen := make(map[string]struct{}, len(fields))
	out := fields[:0]
	for _, f := range fields {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

func feedInterestLang(ctx context.Context) string {
	info, ok := ClientInfoFrom(ctx)
	if !ok {
		return "en"
	}
	code := strings.ToLower(info.LangCode)
	if i := strings.IndexAny(code, "-_"); i > 0 {
		code = code[:i]
	}
	switch code {
	case "uk", "ru":
		return code
	case "be":
		return "ru"
	}
	return "en"
}

func canonicalFeedInterests(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if !feedInterestCategoryKnown(id) {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func feedInterestsHash(lang string, selected []int) int64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "v1|%s|%d\n", lang, len(feedInterestCatalog))
	for _, def := range feedInterestCatalog {
		fmt.Fprintf(h, "%d|%s|%s|%d\n", def.ID, def.Emoji, def.Titles[lang], len(def.Keywords))
	}
	for _, id := range selected {
		fmt.Fprintf(h, "s%d\n", id)
	}
	return int64(h.Sum64() & math.MaxInt64)
}

func (r *Router) onFeedGetInterestCategories(ctx context.Context, req *tg.FeedGetInterestCategoriesRequest) (tg.FeedInterestCategoriesClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	selected := []int{}
	if r.deps.Feed != nil {
		stored, _, err := r.deps.Feed.GetFeedInterests(ctx, userID)
		if err != nil {
			r.logFeedError("interests", err)
			return nil, internalErr()
		}
		selected = canonicalFeedInterests(stored)
	}
	lang := feedInterestLang(ctx)
	if req != nil && req.Hash != 0 && req.Hash == feedInterestsHash(lang, selected) {
		return &tg.FeedInterestCategoriesNotModified{}, nil
	}
	categories := make([]tg.FeedInterestCategory, 0, len(feedInterestCatalog))
	for _, def := range feedInterestCatalog {
		title := def.Titles[lang]
		if title == "" {
			title = def.Titles["en"]
		}
		category := tg.FeedInterestCategory{ID: def.ID, Title: title}
		if def.Emoji != "" {
			category.SetEmoji(def.Emoji)
		}
		categories = append(categories, category)
	}
	return &tg.FeedInterestCategories{Categories: categories, Selected: selected}, nil
}

func (r *Router) onFeedSetInterestCategories(ctx context.Context, req *tg.FeedSetInterestCategoriesRequest) (bool, error) {
	if req == nil {
		return false, inputRequestInvalidErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if r.deps.Feed == nil {
		return true, nil
	}
	ids := req.CategoryIDs
	if len(ids) > domain.MaxFeedInterestCategories {
		ids = ids[:domain.MaxFeedInterestCategories]
	}
	// Unknown ids (a catalog the client cached before a change) are dropped,
	// not rejected.
	if err := r.deps.Feed.SetFeedInterests(ctx, userID, canonicalFeedInterests(ids), int(r.clock.Now().Unix())); err != nil {
		r.logFeedError("set interests", err)
		return false, internalErr()
	}
	return true, nil
}

// --- like / not interested ---

func feedFeedbackAffinity(kind domain.FeedFeedbackKind) float64 {
	switch kind {
	case domain.FeedFeedbackLike:
		return feedLikeAffinity
	case domain.FeedFeedbackDislike:
		return feedDislikeAffinity
	}
	return 0
}

func (r *Router) onFeedPostFeedback(ctx context.Context, peer tg.InputPeerClass, msgID int, kind domain.FeedFeedbackKind) (bool, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if msgID <= 0 {
		return false, messageIDInvalidErr()
	}
	channelID, err := r.channelIDFromLegacyInputPeerChecked(ctx, userID, peer)
	if err != nil {
		return false, err
	}
	if r.deps.Feed == nil {
		return true, nil
	}
	now := int(r.clock.Now().Unix())
	prev, err := r.deps.Feed.SetFeedPostFeedback(ctx, userID, domain.FeedPostKey{ChannelID: channelID, MsgID: msgID}, kind, now)
	if err != nil {
		r.logFeedError("post feedback", err)
		return false, internalErr()
	}
	if delta := feedFeedbackAffinity(kind) - feedFeedbackAffinity(prev); delta != 0 {
		if err := r.deps.Feed.AddFeedChannelAffinity(ctx, userID, map[int64]float64{channelID: delta}, now); err != nil {
			r.logFeedError("post feedback affinity", err)
		}
	}
	return true, nil
}

// --- messages.reportFeedEvents ---

// feedEventAffinity is what one engagement event adds to its channel's
// affinity. Plain impressions count only when the post stayed on screen.
func feedEventAffinity(ev tg.InputFeedEvent) float64 {
	switch ev.Action {
	case "open_channel":
		return 0.6
	case "open_post":
		return 0.5
	case "open_media", "open_link", "open_iv":
		return 0.4
	case "expand", "opened":
		return 0.3
	case "list_view":
		if d, ok := ev.GetDurationMs(); ok && d >= 4000 {
			return 0.1
		}
	}
	return 0
}

func (r *Router) onMessagesReportFeedEvents(ctx context.Context, req *tg.MessagesReportFeedEventsRequest) (bool, error) {
	if req == nil || len(req.Events) == 0 {
		return true, nil
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if r.deps.Feed == nil {
		return true, nil
	}
	events := req.Events
	if len(events) > domain.MaxFeedEvents {
		events = events[:domain.MaxFeedEvents]
	}
	deltas := make(map[int64]float64)
	for _, ev := range events {
		if !utf8.ValidString(ev.Action) {
			continue
		}
		w := feedEventAffinity(ev)
		if w == 0 {
			continue
		}
		// Only the reporting account's own ranking reads this, so the channel
		// id is taken as given (no access check per event).
		channelID, ok := channelIDFromLegacyInputPeer(userID, ev.Peer)
		if !ok || channelID <= 0 {
			continue
		}
		deltas[channelID] = math.Min(feedEventAffinityCap, deltas[channelID]+w)
	}
	if len(deltas) == 0 {
		return true, nil
	}
	// Telemetry: never fail the client over it.
	if err := r.deps.Feed.AddFeedChannelAffinity(ctx, userID, deltas, int(r.clock.Now().Unix())); err != nil {
		r.logFeedError("feed events affinity", err)
	}
	return true, nil
}

func (r *Router) logFeedError(what string, err error) {
	if r.log != nil {
		r.log.Warn("feed: "+what+" failed", zap.Error(err))
	}
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n])
}
