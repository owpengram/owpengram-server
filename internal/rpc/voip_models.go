package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/seed/voipmodel"
)

// onMessagesGetVoipModels returns the bundled Opus DNN weights document
// (internal/seed/voipmodel, seeded by files.Service.SeedVoipModel). Clients
// feed it to tgcalls for deep redundancy and deep PLC. The method never fails:
// an unknown version, a missing files service or an unseeded / damaged
// document all answer an empty vector, and calls simply run without the model.
func (r *Router) onMessagesGetVoipModels(ctx context.Context, version int) ([]tg.VoipModel, error) {
	empty := []tg.VoipModel{}
	if version != voipmodel.Version || r.deps.Files == nil {
		return empty, nil
	}
	doc, found, err := r.deps.Files.GetDocument(ctx, voipmodel.DocumentID)
	if err != nil || !found || doc.ID != voipmodel.DocumentID || doc.Size != voipmodel.Size || doc.DCID <= 0 {
		return empty, nil
	}
	return []tg.VoipModel{{
		Document: tgDocument(doc),
		Version:  voipmodel.Version,
	}}, nil
}
