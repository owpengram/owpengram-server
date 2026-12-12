package hdkey

import (
	"errors"
	"strings"
	"testing"
)

// BIP32 test vectors 1 and 2 (public derivation steps only: a public parent
// can derive its non-hardened children).
func TestBIP32PublicDerivationVectors(t *testing.T) {
	cases := []struct {
		name   string
		parent string
		index  uint32
		want   string
	}{
		{
			name:   "vector1 m/0H -> m/0H/1",
			parent: "xpub68Gmy5EdvgibQVfPdqkBBCHxA5htiqg55crXYuXoQRKfDBFA1WEjWgP6LHhwBZeNK1VTsfTFUHCdrfp1bgwQ9xv5ski8PX9rL2dZXvgGDnw",
			index:  1,
			want:   "xpub6ASuArnXKPbfEwhqN6e3mwBcDTgzisQN1wXN9BJcM47sSikHjJf3UFHKkNAWbWMiGj7Wf5uMash7SyYq527Hqck2AxYysAA7xmALppuCkwQ",
		},
		{
			name:   "vector1 m/0H/1/2H -> m/0H/1/2H/2",
			parent: "xpub6D4BDPcP2GT577Vvch3R8wDkScZWzQzMMUm3PWbmWvVJrZwQY4VUNgqFJPMM3No2dFDFGTsxxpG5uJh7n7epu4trkrX7x7DogT5Uv6fcLW5",
			index:  2,
			want:   "xpub6FHa3pjLCk84BayeJxFW2SP4XRrFd1JYnxeLeU8EqN3vDfZmbqBqaGJAyiLjTAwm6ZLRQUMv1ZACTj37sR62cfN7fe5JnJ7dh8zL4fiyLHV",
		},
		{
			name:   "vector1 m/0H/1/2H/2 -> m/0H/1/2H/2/1000000000",
			parent: "xpub6FHa3pjLCk84BayeJxFW2SP4XRrFd1JYnxeLeU8EqN3vDfZmbqBqaGJAyiLjTAwm6ZLRQUMv1ZACTj37sR62cfN7fe5JnJ7dh8zL4fiyLHV",
			index:  1000000000,
			want:   "xpub6H1LXWLaKsWFhvm6RVpEL9P4KfRZSW7abD2ttkWP3SSQvnyA8FSVqNTEcYFgJS2UaFcxupHiYkro49S8yGasTvXEYBVPamhGW6cFJodrTHy",
		},
		{
			name:   "vector2 m -> m/0",
			parent: "xpub661MyMwAqRbcFW31YEwpkMuc5THy2PSt5bDMsktWQcFF8syAmRUapSCGu8ED9W6oDMSgv6Zz8idoc4a6mr8BDzTJY47LJhkJ8UB7WEGuduB",
			index:  0,
			want:   "xpub69H7F5d8KSRgmmdJg2KhpAK8SR3DjMwAdkxj3ZuxV27CprR9LgpeyGmXUbC6wb7ERfvrnKZjXoUmmDznezpbZb7ap6r1D3tgFxHmwMkQTPH",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent, err := Parse(tc.parent)
			if err != nil {
				t.Fatalf("parse parent: %v", err)
			}
			if parent.String() != tc.parent {
				t.Fatalf("round trip = %s", parent.String())
			}
			child, err := parent.Child(tc.index)
			if err != nil {
				t.Fatalf("child: %v", err)
			}
			if got := child.String(); got != tc.want {
				t.Fatalf("child = %s\nwant    %s", got, tc.want)
			}
		})
	}
}

func TestChildRejectsHardened(t *testing.T) {
	k, err := Parse("xpub661MyMwAqRbcFtXgS5sYJABqqG9YLmC4Q1Rdap9gSE8NqtwybGhePY2gZ29ESFjqJoCu1Rupje8YtGqsefD265TMg7usUDFdp6W1EGMcet8")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Child(HardenedOffset); !errors.Is(err, ErrHardenedChild) {
		t.Fatalf("hardened child err = %v", err)
	}
}

func TestParseRejectsPrivateMaterial(t *testing.T) {
	// An xprv built from a valid xpub payload with the private version and a
	// 0x00-prefixed key, so the checksum is right and only the content says
	// "private".
	pub, err := Parse("xpub661MyMwAqRbcFtXgS5sYJABqqG9YLmC4Q1Rdap9gSE8NqtwybGhePY2gZ29ESFjqJoCu1Rupje8YtGqsefD265TMg7usUDFdp6W1EGMcet8")
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 0, 78)
	raw = append(raw, versionXprv[:]...)
	raw = append(raw, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	raw = append(raw, pub.ChainCode[:]...)
	raw = append(raw, 0x00)
	raw = append(raw, make([]byte, 32)...)
	raw[len(raw)-1] = 1
	xprv := base58CheckEncode(raw)
	if !strings.HasPrefix(xprv, "xprv") {
		t.Fatalf("constructed key %s does not look like an xprv", xprv)
	}
	// A key with the public version but a private (0x00) key byte.
	rawPubVersion := append([]byte(nil), raw...)
	copy(rawPubVersion[:4], versionXpub[:])
	sneaky := base58CheckEncode(rawPubVersion)

	for name, in := range map[string]string{
		"xprv":               xprv,
		"xpub-with-priv-key": sneaky,
		"hex key":            "0x4646464646464646464646464646464646464646464646464646464646464646",
		"bare hex key":       "4646464646464646464646464646464646464646464646464646464646464646",
		"mnemonic":           "test test test test test test test test test test test junk",
		"mnemonic 24":        strings.Repeat("abandon ", 23) + "art",
		"wif":                "5HueCGU8rMjxEXxiPuD5BDku4MkFqeZyd4dZ1jvhTVqvbTLvyTJ",
		"tprv prefix":        "tprv8ZgxMBicQKsPd7Uf69XL1XwhmjHopUGep8GuEiJDZmbQz6o58LninorQAfcKZWARbtRtfnLcJ5MQ2AtHcQJCCRUcMRvmDUjyEmNUWwx8UbK",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(in); !errors.Is(err, ErrPrivateMaterial) {
				t.Fatalf("Parse(%s) err = %v, want ErrPrivateMaterial", name, err)
			}
		})
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "xpub", "0x1234", "xpub661MyMwAqRbcFtXgS5sYJABqqG9YLmC4Q1Rdap9gSE8NqtwybGhePY2gZ29ESFjqJoCu1Rupje8YtGqsefD265TMg7usUDFdp6W1EGMcet9"} {
		if _, err := Parse(in); err == nil {
			t.Fatalf("Parse(%q) accepted", in)
		}
	}
}

func TestExternalChainDepths(t *testing.T) {
	master, err := Parse("xpub661MyMwAqRbcFtXgS5sYJABqqG9YLmC4Q1Rdap9gSE8NqtwybGhePY2gZ29ESFjqJoCu1Rupje8YtGqsefD265TMg7usUDFdp6W1EGMcet8")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ExternalChain(master); err == nil {
		t.Fatal("depth-0 key accepted as an account key")
	}
}

// EIP-55's own examples.
func TestChecksumAddress(t *testing.T) {
	for _, want := range []string{
		"0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed",
		"0xfB6916095ca1df60bB79Ce92cE3Ea74c37c5d359",
		"0xdbF03B407c01E7cD3CBea99509d93f8DDDC8C6FB",
		"0xD1220A0cf47c7B9Be7A2E6BA89F429762e7b9aDb",
	} {
		if got := ChecksumAddress(strings.ToLower(want)); got != want {
			t.Fatalf("ChecksumAddress = %s, want %s", got, want)
		}
	}
}
