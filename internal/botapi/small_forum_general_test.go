package botapi

import (
	"context"
	"net/http"
	"testing"

	"telesrv/internal/domain"
)

type fakeGeneralForumGateway struct {
	fakeBotAPIGateway
	edits []domain.EditChannelForumTopicRequest
}

func (g *fakeGeneralForumGateway) BotAPIEditGeneralForumTopic(_ context.Context, _, _ int64, edit domain.EditChannelForumTopicRequest) (bool, error) {
	g.edits = append(g.edits, edit)
	return true, nil
}

func TestGeneralForumTopicMethodsAreRouted(t *testing.T) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeGeneralForumGateway{}
	h := (&handler{bots: bots, gateway: gateway}).routes()
	for _, method := range []string{"editGeneralForumTopic", "closeGeneralForumTopic", "reopenGeneralForumTopic", "hideGeneralForumTopic", "unhideGeneralForumTopic"} {
		rec := performBotAPIRequest(t, h, bots.profile, method, `{"chat_id":-1002000000001,"name":"Lobby"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}
	if len(gateway.edits) != 5 {
		t.Fatalf("edits = %+v", gateway.edits)
	}
	e := gateway.edits
	if e[0].Title == nil || *e[0].Title != "Lobby" || e[0].Closed != nil ||
		e[1].Closed == nil || !*e[1].Closed || e[2].Closed == nil || *e[2].Closed ||
		e[3].Hidden == nil || !*e[3].Hidden || e[4].Hidden == nil || *e[4].Hidden || e[4].Title != nil {
		t.Fatalf("edits = %+v", e)
	}
}
