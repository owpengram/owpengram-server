// Package speechmodels lists the on-device speech models that
// messages.getTranscriptionModels hands to clients: tinylid (spoken language
// identification), Silero VAD, tinypar (paragraphs) and the tinyasr
// recognizer packs, all from https://github.com/dkaraush/tinyasr (GPL-3.0;
// see LICENSE and README.md next to this file).
//
// The model files are not in this repository (about 1.4 GB). The manifest
// pins each one to an upstream commit and its sha256; the server downloads
// them in the background after startup (files.Service.SeedSpeechModels),
// verifies them and stores each once in blob storage as a system document.
// The files are served exactly as upstream gzipped them.
//
// A client sends messages.getTranscriptionModels(version) with its tinyasr
// library version (tinyasr_version()). For every line (one file name), the
// server answers the newest seeded record whose MinVersion is at most that
// version. MinVersion is the oldest library that reads the file:
//
//	TZF3 → 3, TZF4 → 4, TZF5 → 5, TZF6 → 6, TZF7 → 7 (also Silero VAD v6),
//	tinypar → 8, TZF7 with arch=zapformer → 9.
//
// Silero VAD v5 and tinylid (TLID v1) load in every library version.
//
// Pins as of 2026-12-16: iOS 58acbfd and desktop e034289 are version 6,
// Android 70dc778 is version 9.
//
// A changed file must get a new record with a new DocumentID: clients cache a
// model by document id.
package speechmodels

// Record is one transcriptionModel the server can list.
type Record struct {
	// FileName is the document's file name. It also names the record's
	// line: records with the same file name replace each other, and a client
	// gets the newest it can read. iOS derives a pack's name from it (minus
	// ".tzf.gz").
	FileName string
	// Commit is the upstream tinyasr commit the file is taken from (the last
	// commit that changed it), Path its path there.
	Commit string
	Path   string
	// SHA256 is the hex digest of the gzipped file; Size its length.
	SHA256 string
	Size   int64
	// Languages is the record's languages vector: a pack's own codes, read
	// from the file's header in the file's order, or the marker of tinylid,
	// the VAD or tinypar.
	Languages []string
	// MinVersion is the oldest tinyasr library version that reads the file.
	MinVersion int
	// DocumentID / AccessHash: the system document carrying the file.
	DocumentID int64
	AccessHash int64
}

// Markers of the records that are not recognizer packs.
const (
	LanguageIdentifierMarker = "tinylid"
	VoiceActivityMarker      = "silero-vad"
	ParagraphsMarker         = "tinypar"
)

// MimeType of every model document.
const MimeType = "application/gzip"

// DefaultBaseURL is where the files are downloaded from:
// <base>/<commit>/<path>.
const DefaultBaseURL = "https://raw.githubusercontent.com/dkaraush/tinyasr"

// IsPack reports whether r is a tinyasr recognizer pack.
func (r Record) IsPack() bool {
	if len(r.Languages) != 1 {
		return len(r.Languages) > 0
	}
	switch r.Languages[0] {
	case LanguageIdentifierMarker, VoiceActivityMarker, ParagraphsMarker:
		return false
	}
	return true
}

// URL is the file's download address under base (DefaultBaseURL when empty).
func (r Record) URL(base string) string {
	if base == "" {
		base = DefaultBaseURL
	}
	for len(base) > 0 && base[len(base)-1] == '/' {
		base = base[:len(base)-1]
	}
	return base + "/" + r.Commit + "/" + r.Path
}

// ForVersion returns, in manifest order, the record each line serves to a
// client whose library is version: the newest record with MinVersion <=
// version for which available reports true. A list without a single pack is
// returned empty, since tinylid and the VAD alone are of no use.
func ForVersion(version int, available func(Record) bool) []Record {
	chosen := map[string]int{} // line → index into Records
	var order []string
	for i, r := range Records {
		if r.MinVersion > version || (available != nil && !available(r)) {
			continue
		}
		j, ok := chosen[r.FileName]
		if !ok {
			order = append(order, r.FileName)
			chosen[r.FileName] = i
			continue
		}
		if r.MinVersion > Records[j].MinVersion {
			chosen[r.FileName] = i
		}
	}
	out := make([]Record, 0, len(order))
	hasPack := false
	for _, line := range order {
		r := Records[chosen[line]]
		hasPack = hasPack || r.IsPack()
		out = append(out, r)
	}
	if !hasPack {
		return []Record{}
	}
	return out
}

// Records is the manifest, in the order the server lists the lines. Order
// matters to the clients: among packs writing a language equally well, the
// first listed takes it. en-ru-uk comes first so that it owns English; for
// version 9 the dedicated fa and bn models come before en-fa and
// gu-bn-pa-si-or-as.
var Records = []Record{
	{
		FileName: "tinylid.bin.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/tinylid.bin.gz",
		SHA256: "3c5a84e8ef21c8245f07a9fe1f3ea2c0bf1366b2a2db7ecc26668d491ecf8e79", Size: 3878012,
		Languages: []string{LanguageIdentifierMarker}, MinVersion: 1,
		DocumentID: 2503101026485840352, AccessHash: 1157740416574806801,
	},
	{
		// Silero VAD v5: libraries before version 7 read only v5.
		FileName: "silero_vad.onnx.gz", Commit: "3a60772c21218637d3a0d6dea246d789d61db65f", Path: "models/silero_vad.onnx.gz",
		SHA256: "cf8770c9376f65ffb8c6667bbca0edb993d9768902b3a0200b1041bcb16adaa4", Size: 1945092,
		Languages: []string{VoiceActivityMarker}, MinVersion: 1,
		DocumentID: 3422775014951001865, AccessHash: 3856930228501967151,
	},
	{
		// Silero VAD v6.
		FileName: "silero_vad.onnx.gz", Commit: "890dcd172bbcb04db72b5539b44c519a920670a4", Path: "models/silero_vad.onnx.gz",
		SHA256: "4f4fd094f7d05a852d037c5c190c91fd2c0b87047f4f788da63ad7322e7fbc13", Size: 1936861,
		Languages: []string{VoiceActivityMarker}, MinVersion: 7,
		DocumentID: 3435748610876737067, AccessHash: 2128304216084629672,
	},
	{
		FileName: "tinypar.tpar.gz", Commit: "7c066a20c54601ecb909f457fd0e8cf10d3f271d", Path: "models/tinypar.tpar.gz",
		SHA256: "e8b35212b43fd673de7fd86ced813fe44a2b126132a52b1c394d227e04917f4c", Size: 714848,
		Languages: []string{ParagraphsMarker}, MinVersion: 8,
		DocumentID: 3512093128088033782, AccessHash: 3465824177527779713,
	},
	{
		FileName: "en-ru-uk.tzf.gz", Commit: "58079749c5b6b7a42b5fba3a7d14f9e65af2baa1", Path: "models/en-ru-uk.tzf.gz",
		SHA256: "5215d4e6c90b9c119f1267862d83833ba5b6ea9c28c5df4ebefe4265e26f2f53", Size: 33400935,
		Languages: []string{"en", "ru", "uk"}, MinVersion: 3,
		DocumentID: 2577864846390015122, AccessHash: 1764085989474740567,
	},
	{
		FileName: "en-es-it-pt.tzf.gz", Commit: "58079749c5b6b7a42b5fba3a7d14f9e65af2baa1", Path: "models/en-es-it-pt.tzf.gz",
		SHA256: "7f2dcfcf16abd076769291aff538afa48ae08697c1ec69b90c7b9896f28b2e20", Size: 32201841,
		Languages: []string{"en", "es", "it", "pt"}, MinVersion: 3,
		DocumentID: 3856840896222446302, AccessHash: 3491334868492652156,
	},
	{
		FileName: "uz.tzf.gz", Commit: "58079749c5b6b7a42b5fba3a7d14f9e65af2baa1", Path: "models/uz.tzf.gz",
		SHA256: "525696fb30a35ca5adb5615faec55553f451b9c2aa5401b33fa15bec2ae833b6", Size: 34192850,
		Languages: []string{"en", "uz-Latn", "uz-Latin-Russian", "uz-Cyrl"}, MinVersion: 3,
		DocumentID: 3464431754646173390, AccessHash: 1583760427072385620,
	},
	{
		FileName: "fa.tzf.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/fa.tzf.gz",
		SHA256: "aaec798b1752cac92070a21f76ade1eb5773d118990345006f92891978a81514", Size: 35815700,
		Languages: []string{"fa"}, MinVersion: 9,
		DocumentID: 4131450556042254814, AccessHash: 2007654932680275223,
	},
	{
		FileName: "en-fa.tzf.gz", Commit: "58079749c5b6b7a42b5fba3a7d14f9e65af2baa1", Path: "models/en-fa.tzf.gz",
		SHA256: "026ec5da9f9eede7619f2c18e1fe2766a389dd6368f998572d2edc7cb9e36411", Size: 30111631,
		Languages: []string{"en", "fa"}, MinVersion: 3,
		DocumentID: 4257917819504017152, AccessHash: 3910353702320247143,
	},
	{
		FileName: "en-km.tzf.gz", Commit: "58079749c5b6b7a42b5fba3a7d14f9e65af2baa1", Path: "models/en-km.tzf.gz",
		SHA256: "3c967ecf85208ef859f8610084df306b844f01a82f072aeda1413f960774d590", Size: 30127841,
		Languages: []string{"en", "km"}, MinVersion: 3,
		DocumentID: 3126488166411917464, AccessHash: 1776383733479156791,
	},
	{
		// Arabic for libraries 4-6 (TZF4).
		FileName: "ar.tzf.gz", Commit: "42d8e11e13653f73c99978521de1c5dd145d0332", Path: "models/ar.tzf.gz",
		SHA256: "89858e8d711c3f4edf6b4d48c66a17404b4a228ae5a8c9cf984d7fb44469aaa1", Size: 31301696,
		Languages: arabic, MinVersion: 4,
		DocumentID: 3097665368068880625, AccessHash: 4536609482043747501,
	},
	{
		// Arabic retrained, with its own VAD thresholds (TZF7).
		FileName: "ar.tzf.gz", Commit: "890dcd172bbcb04db72b5539b44c519a920670a4", Path: "models/ar.tzf.gz",
		SHA256: "5fe1ead077de58c3ad899b9ca8f25bf64797872ca8f8a380d41a8ed927e8cbb4", Size: 31288207,
		Languages: arabic, MinVersion: 7,
		DocumentID: 2545485099723121619, AccessHash: 1168020822072136464,
	},
	{
		FileName: "id-ms.tzf.gz", Commit: "9340f7f4835f4f66af323af55a444256a1bc1c97", Path: "models/id-ms.tzf.gz",
		SHA256: "6182c427226c7ac59e92690fb86cde8414eba8ecb41af1d048bfb19d0e552756", Size: 31307751,
		Languages: []string{"id", "ms"}, MinVersion: 4,
		DocumentID: 3094301887626878026, AccessHash: 1694912651046397990,
	},
	{
		FileName: "fr-de.tzf.gz", Commit: "9340f7f4835f4f66af323af55a444256a1bc1c97", Path: "models/fr-de.tzf.gz",
		SHA256: "bad824503ae2250abab9004e36e863746e540209e01200a2294314e185a6b226", Size: 32274593,
		Languages: []string{"fr", "de"}, MinVersion: 5,
		DocumentID: 2564847077173205987, AccessHash: 1433785464449949276,
	},
	{
		FileName: "zh.tzf.gz", Commit: "2b451dbc9fe3d6210053e6768fa640026a3ad4b5", Path: "models/zh.tzf.gz",
		SHA256: "5c381dab6ed388ac485c957835e3fe0d67edaebf00c98163b0666dabab478eea", Size: 37248441,
		Languages: []string{"zh-Hans", "zh-Hant"}, MinVersion: 6,
		DocumentID: 3723504080150380907, AccessHash: 1864477024990549178,
	},
	{
		FileName: "yue.tzf.gz", Commit: "70ba462fabf7683f1da0252f8223a94396aca4f6", Path: "models/yue.tzf.gz",
		SHA256: "8e7cce5aed5c546930259bb7f0eb5073b72194c2a403775b5b30e00c32fec29e", Size: 39728127,
		Languages: []string{"yue"}, MinVersion: 9,
		DocumentID: 3993341361474688727, AccessHash: 1744826276696396594,
	},
	{
		FileName: "tr-az.tzf.gz", Commit: "010dff56302113c244c2827dd23d936960a18660", Path: "models/tr-az.tzf.gz",
		SHA256: "84120b4649fa4d0d44888ef149d03cac9e4cdfd895d3dd17739f07cc63c85f67", Size: 31313514,
		Languages: []string{"tr", "az"}, MinVersion: 4,
		DocumentID: 4510407210947054632, AccessHash: 3834118738665846089,
	},
	{
		FileName: "hi-mr-ur.tzf.gz", Commit: "bcf0eb100590d737f07952736d9391fa18d88c49", Path: "models/hi-mr-ur.tzf.gz",
		SHA256: "5f537351717b1770462a9d5b5c073e02a8f861b7610afcf517f7b7127cff3840", Size: 31845599,
		Languages: []string{"hi", "hi-Deva", "mr", "mr-Deva", "ur"}, MinVersion: 6,
		DocumentID: 4169239247630875460, AccessHash: 2237240724187054239,
	},
	{
		FileName: "pl-cs-sk.tzf.gz", Commit: "074a32767c4e9a1088355399156372b38ee09354", Path: "models/pl-cs-sk.tzf.gz",
		SHA256: "571550b959e5214de3d8426db75cf108eda63bb532795200c32f0838fbb91849", Size: 31813790,
		Languages: []string{"pl", "cs", "sk"}, MinVersion: 6,
		DocumentID: 4450057687645357734, AccessHash: 1512011336397003011,
	},
	{
		FileName: "bg-sr-hr-bs-sl-mk.tzf.gz", Commit: "3538f9f8cc4f4ca2414dd949b4749c6d4282ed8a", Path: "models/bg-sr-hr-bs-sl-mk.tzf.gz",
		SHA256: "633afa5ce0d5f8395bf340c40d74135e8c688e9039d7a29b2f3793ceb1fe55a9", Size: 36792926,
		Languages: []string{"bg", "sr", "sr_latn", "hr", "bs", "sl", "mk"}, MinVersion: 9,
		DocumentID: 3829490754429309455, AccessHash: 1706037124356105052,
	},
	{
		FileName: "ko.tzf.gz", Commit: "4171b3adb0b5fbeb99864435910d21cc40057652", Path: "models/ko.tzf.gz",
		SHA256: "90628502ceb88b0d06f7d47a0d01f2a2c5be7ff5df940050c8a58837396a24f0", Size: 37771646,
		Languages: []string{"ko"}, MinVersion: 9,
		DocumentID: 2325972668028841430, AccessHash: 1159500652138334967,
	},
	{
		FileName: "vi.tzf.gz", Commit: "4171b3adb0b5fbeb99864435910d21cc40057652", Path: "models/vi.tzf.gz",
		SHA256: "3181dd5e2382c447fb09e204b90dd43f5cf93d44dab32ee20bb2b162cee139bb", Size: 36794081,
		Languages: []string{"vi"}, MinVersion: 9,
		DocumentID: 3124919518380961931, AccessHash: 4483812175555759101,
	},
	{
		FileName: "nl-sv-no-da-is-af.tzf.gz", Commit: "8ca4715e57fce38e7e48a3fc2558776dd29b1d53", Path: "models/nl-sv-no-da-is-af.tzf.gz",
		SHA256: "f3953e13b986071c11fc333ae6d9ca973fc0a67e9364fb5203e4ac7082e8d234", Size: 38278216,
		Languages: []string{"nl", "sv", "no-Bokmål", "no-Nynorsk", "da", "is", "af"}, MinVersion: 9,
		DocumentID: 4320452037203394407, AccessHash: 3750800979784018812,
	},
	{
		FileName: "ja.tzf.gz", Commit: "b7f4825ec109cfa681f408c26cffec82300fdfd8", Path: "models/ja.tzf.gz",
		SHA256: "a45ae9ceefd835f445129186d305162ee40a2c7603b2c8bd762e4a51cbb303d7", Size: 38764152,
		Languages: []string{"ja", "ja-Hira", "ja-Kana"}, MinVersion: 9,
		DocumentID: 4190004892523145704, AccessHash: 1970049209250600483,
	},
	{
		FileName: "he.tzf.gz", Commit: "9511b37225efa610c9b7c7740d735c81f3fd03aa", Path: "models/he.tzf.gz",
		SHA256: "dcda824d137c690816796803af6dfccaab82beb3a1d9387e446803b12aa2d365", Size: 37799563,
		Languages: []string{"he"}, MinVersion: 9,
		DocumentID: 4584213768540011146, AccessHash: 1264078327382619592,
	},
	{
		FileName: "kk-ky.tzf.gz", Commit: "525b2b7746dc7d08d89227741956cae111c31232", Path: "models/kk-ky.tzf.gz",
		SHA256: "8cebf29c2f128fbbeed46a93681f47303dc80d0418a723671ba56fe2c2da1f06", Size: 37766871,
		Languages: []string{"kk", "ky"}, MinVersion: 9,
		DocumentID: 2631655271565230717, AccessHash: 2168355951635830881,
	},
	{
		FileName: "th-lo.tzf.gz", Commit: "d3834d1ef2eaee087522bed93b2a01e93cf98518", Path: "models/th-lo.tzf.gz",
		SHA256: "eb8454822468b5d6b84846cd51ad92b1714278d435cefb818f8b43de68916e5c", Size: 36804890,
		Languages: []string{"th", "lo"}, MinVersion: 9,
		DocumentID: 3459103447843359448, AccessHash: 1742600286825283167,
	},
	{
		FileName: "my.tzf.gz", Commit: "d3834d1ef2eaee087522bed93b2a01e93cf98518", Path: "models/my.tzf.gz",
		SHA256: "d0deec7b8c745e5f66424c3b98e745d300b0c5f881372a040216dfcbdffda7ce", Size: 35838550,
		Languages: []string{"my"}, MinVersion: 9,
		DocumentID: 4301769681086761349, AccessHash: 4191716962574240952,
	},
	{
		FileName: "bn.tzf.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/bn.tzf.gz",
		SHA256: "acf676cdf33b97072f83224a5af7af105f1a4d86d7e448b6a4afc5d387cba791", Size: 35834382,
		Languages: []string{"bn"}, MinVersion: 9,
		DocumentID: 2729943804564360868, AccessHash: 4374292552617636086,
	},
	{
		FileName: "gu-bn-pa-si-or-as.tzf.gz", Commit: "bd8e59900de75a18ce1dc0041d6afb703a53c117", Path: "models/gu-bn-pa-si-or-as.tzf.gz",
		SHA256: "5199fb8981ed019731d7baa1b078043607814b9c10ee76f0ef741a4583d9c83d", Size: 38290793,
		Languages: []string{"gu", "bn", "pa", "si", "or", "as"}, MinVersion: 9,
		DocumentID: 2786620517756652075, AccessHash: 4034195388985240795,
	},
	{
		FileName: "ta-te-kn-ml.tzf.gz", Commit: "047358f19e381ea73b4e492a9ffc2913b6225cc1", Path: "models/ta-te-kn-ml.tzf.gz",
		SHA256: "650a602c38c3472f0edc7aed79419fa059dc1b8887dc2e49e2333503add04853", Size: 38749394,
		Languages: []string{"ta", "te", "kn", "ml"}, MinVersion: 9,
		DocumentID: 2307207990242205566, AccessHash: 1389217144176285169,
	},
	{
		FileName: "hu-fi-et.tzf.gz", Commit: "badcc8528b3d6a6c1745328d6ec387589e980f09", Path: "models/hu-fi-et.tzf.gz",
		SHA256: "1a9748a89206e1dd0d34111d36e9c26e6ce81118da9258287601adcaaebca353", Size: 37774766,
		Languages: []string{"hu", "fi", "et"}, MinVersion: 9,
		DocumentID: 3699544055654006690, AccessHash: 1403648658490770158,
	},
	{
		FileName: "ro-sq.tzf.gz", Commit: "f50c63d42b985eac40ea987f2988372c4d6d2383", Path: "models/ro-sq.tzf.gz",
		SHA256: "3ded1e7a2330cf38ebabbf1521d90f91ab6f3c32fbf01be009910fc190546d91", Size: 36809390,
		Languages: []string{"ro", "sq"}, MinVersion: 9,
		DocumentID: 3342212767580837237, AccessHash: 1523699671545338697,
	},
	{
		FileName: "el.tzf.gz", Commit: "527796edbf93947bc7f6dd1eb170f137e2359180", Path: "models/el.tzf.gz",
		SHA256: "d3f8672c1908d2bcc34c92ee33b32ea89deea0c0e94559b923d5b4a7f3cc2361", Size: 35845004,
		Languages: []string{"el"}, MinVersion: 9,
		DocumentID: 2531077543877951618, AccessHash: 4280441573208095875,
	},
	{
		FileName: "ka-hy.tzf.gz", Commit: "70ba462fabf7683f1da0252f8223a94396aca4f6", Path: "models/ka-hy.tzf.gz",
		SHA256: "28977ea8f4dae34968e1bc8f717dc8c34773fdbad97e5991c4fa369e22e5d73b", Size: 36813389,
		Languages: []string{"ka", "hy"}, MinVersion: 9,
		DocumentID: 2564624719110247550, AccessHash: 1749798551346109951,
	},
	{
		FileName: "lt-lv.tzf.gz", Commit: "70ba462fabf7683f1da0252f8223a94396aca4f6", Path: "models/lt-lv.tzf.gz",
		SHA256: "908d833e27a77289c20ff114b9567e45836d33eb7b79af037df649906b7d6991", Size: 36807639,
		Languages: []string{"lt", "lv"}, MinVersion: 9,
		DocumentID: 2577267671617034126, AccessHash: 1603049374382891720,
	},
	{
		FileName: "ku.tzf.gz", Commit: "0b6d23a80ef621933a8845df752a714553279a56", Path: "models/ku.tzf.gz",
		SHA256: "9036cad19914bbdef6e57e75632c397bfea8a38fa2c247ac07098deb73e4b04a", Size: 36787172,
		Languages: []string{"ku-Kurmanji", "ku-Sorani"}, MinVersion: 9,
		DocumentID: 4305461850118231703, AccessHash: 3843684867400729192,
	},
	{
		FileName: "mn.tzf.gz", Commit: "525b2b7746dc7d08d89227741956cae111c31232", Path: "models/mn.tzf.gz",
		SHA256: "4ad0c074a4996f2e7de27a96504b5967fb53dc218b1c701c7c7b34d87f50f295", Size: 36715471,
		Languages: []string{"mn"}, MinVersion: 9,
		DocumentID: 3622106355569653064, AccessHash: 1984452699347506606,
	},
	{
		FileName: "tg.tzf.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/tg.tzf.gz",
		SHA256: "33eaf337b15c98673606e8865be06aa5847c329aed16fd623ac80cdf46592785", Size: 36742404,
		Languages: []string{"tg"}, MinVersion: 9,
		DocumentID: 4316386738076082939, AccessHash: 3643950222825206030,
	},
	{
		FileName: "tt-ba.tzf.gz", Commit: "525b2b7746dc7d08d89227741956cae111c31232", Path: "models/tt-ba.tzf.gz",
		SHA256: "ef115fb5378a2dfed47504c39383fb64a57561fdc417044e1732a2959b7feb7c", Size: 37754690,
		Languages: []string{"tt", "ba"}, MinVersion: 9,
		DocumentID: 4389197868966421575, AccessHash: 2291680981253590435,
	},
	{
		FileName: "am.tzf.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/am.tzf.gz",
		SHA256: "51a75b6df8bdc1b1d220015c5a9849499dfe63b8e1c59b7e9d4fa5777f6bb827", Size: 36730123,
		Languages: []string{"am"}, MinVersion: 9,
		DocumentID: 2346367341846356943, AccessHash: 1198907945078196814,
	},
	{
		FileName: "be.tzf.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/be.tzf.gz",
		SHA256: "550c75a2e67f7d9a8f9a294a30d174ea3d4e6823035ce7905581f034c406f744", Size: 36771925,
		Languages: []string{"be"}, MinVersion: 9,
		DocumentID: 3036075279141549301, AccessHash: 1413351138281449718,
	},
	{
		FileName: "tk.tzf.gz", Commit: "25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6", Path: "models/tk.tzf.gz",
		SHA256: "17c8a03f92f6a80f3d20536fea81b685b8fe801f7b2226c767cf0f27fb27c967", Size: 36778359,
		Languages: []string{"tk"}, MinVersion: 9,
		DocumentID: 3276165470977999394, AccessHash: 1185462722875259905,
	},
}

// arabic is the Arabic pack's codes: Modern Standard Arabic and its dialects.
var arabic = []string{"ar", "ar-EG", "ar-Levantine", "ar-Gulf", "ar-IQ", "ar-MA", "ar-DZ", "ar-TN", "ar-LY", "ar-SD", "ar-YE", "ar-MR"}
