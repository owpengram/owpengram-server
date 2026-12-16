// Package voipmodel bundles the Opus deep-learning weights blob that
// messages.getVoipModels hands to clients.
//
// Telegram Desktop (calls_instance.cpp, kVoipModelsVersion = 1) asks for the
// model once a day, downloads the first voipModel's document and accepts it
// only when it is exactly 1,998,208 bytes. The bytes go to tgcalls as
// opusDnnWeights and are loaded into Opus with OPUS_SET_DNN_BLOB, enabling deep
// redundancy (DRED) and deep packet-loss concealment. Desktop builds Opus with
// USE_WEIGHTS_FILE, so without this blob those features stay off.
//
// opus_dnn_weights.bin is produced from the upstream Opus 1.6.1 release
// tarball (https://downloads.xiph.org/releases/opus/opus-1.6.1.tar.gz, sha256
// 6ffcb593207be92584df15b32466ed64bbec99109f007c82205f0194572411a1), the same
// one Telegram/build/prepare/prepare.py pins for desktop, BSD-licensed by
// Xiph.Org and contributors. It is the output of the tarball's
// dnn/write_lpcnet_weights.c built without OSCE (desktop configures Opus with
// OPUS_DRED=ON only), so it holds the pitchdnn, fargan, plc, rdovae encoder
// and rdovae decoder arrays (343 arrays):
//
//	gcc -DOPUS_BUILD -DENABLE_DRED -Iinclude -Icelt -Isilk -Idnn \
//	    dnn/write_lpcnet_weights.c dnn/parse_lpcnet_weights.c -lm
//	./a.out   # writes weights_blob.bin
//
// A different blob must get a new DocumentID: clients cache the model by
// document id and only re-download when the id or the size changes.
package voipmodel

import (
	_ "embed"
)

// Blob is the Opus 1.6.1 DNN weights blob.
//
//go:embed opus_dnn_weights.bin
var Blob []byte

// Version is the messages.getVoipModels version this blob answers.
const Version = 1

// Size is the exact blob length Telegram Desktop accepts (kVoipModelSize).
const Size = 1998208

// SHA256 is the hex digest of Blob.
const SHA256 = "f4aed08a74ad36089194989e17514f0d9cd17ecde4d5c866470ea764387a84c8"

// DocumentID is the system document that carries Blob.
const DocumentID int64 = 5995774965093212603

// DocumentAccessHash pairs with DocumentID.
const DocumentAccessHash int64 = 8621787446074195199

// MimeType of the model document.
const MimeType = "application/octet-stream"

// FileName of the model document.
const FileName = "opus_dnn_weights.bin"
