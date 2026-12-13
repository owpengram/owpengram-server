// Command cryptopay-sweep is the owner's tool for the server's watch-only
// crypto payment receiver (TELESRV_CRYPTOPAY_*). The server only knows an
// extended PUBLIC key; the coins paid to its per-invoice addresses can only
// be moved with the owner's seed phrase, and this tool is where that happens
// -- on the owner's own machine, ideally offline.
//
// Subcommands (the seed phrase is read from stdin or a file, never from the
// command line, and never sent anywhere):
//
//	xpub       OFFLINE  seed -> account xpub for TELESRV_CRYPTOPAY_XPUB (+ first addresses)
//	addresses  OFFLINE  xpub -> deposit addresses (what the server derives)
//	plan       ONLINE   no seed: read balances/nonces/gas price -> plan.json
//	sign       OFFLINE  seed + plan.json -> signed.json (raw transactions)
//	broadcast  ONLINE   no seed: send signed.json's transactions
//
// Typical sweep: run "plan" on an online machine, copy plan.json to the
// offline machine, run "sign" there, copy signed.json back, run "broadcast".
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"strings"
	"time"

	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/app/cryptopay/hdkey"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "xpub":
		err = cmdXPub(os.Args[2:], os.Stdin, os.Stdout)
	case "addresses":
		err = cmdAddresses(os.Args[2:], os.Stdout)
	case "plan":
		err = cmdPlan(os.Args[2:], os.Stdout)
	case "sign":
		err = cmdSign(os.Args[2:], os.Stdin, os.Stdout)
	case "broadcast":
		err = cmdBroadcast(os.Args[2:], os.Stdout)
	case "-h", "--help", "help":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `cryptopay-sweep: owner tool for the OwpenGram crypto payment receiver

  cryptopay-sweep xpub      [-account 0] [-count 5] [-seed-file F] [-passphrase-file F]
  cryptopay-sweep addresses -xpub XPUB [-from 0] [-count 20]
  cryptopay-sweep plan      -xpub XPUB -rpc URL -to 0xDEST -chain-id 11155111 [-count N] [-token SYM:0xcontract:decimals] [-out plan.json]
  cryptopay-sweep sign      -plan plan.json [-seed-file F] [-passphrase-file F] [-out signed.json]
  cryptopay-sweep broadcast -signed signed.json -rpc URL

The seed phrase is read from -seed-file, or from stdin when no file is given.
Run xpub and sign on an offline machine. See docs/crypto-payments.md.
`)
}

// readSecret reads the seed phrase (and optional BIP39 passphrase).
func readSecret(stdin io.Reader, seedFile, passFile string) (mnemonic, passphrase string, err error) {
	if seedFile != "" {
		b, err := os.ReadFile(seedFile)
		if err != nil {
			return "", "", fmt.Errorf("read seed file: %w", err)
		}
		mnemonic = string(b)
	} else {
		fmt.Fprintln(os.Stderr, "Enter the seed phrase (one line), then press Enter:")
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", "", err
		}
		mnemonic = line
	}
	if passFile != "" {
		b, err := os.ReadFile(passFile)
		if err != nil {
			return "", "", fmt.Errorf("read passphrase file: %w", err)
		}
		passphrase = strings.TrimRight(string(b), "\r\n")
	}
	return strings.TrimSpace(mnemonic), passphrase, nil
}

// ---------------------------------------------------------------------------
// xpub / addresses
// ---------------------------------------------------------------------------

func cmdXPub(args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("xpub", flag.ContinueOnError)
	account := fs.Uint("account", 0, "BIP44 account number (m/44'/60'/<account>')")
	count := fs.Int("count", 5, "how many deposit addresses to print")
	seedFile := fs.String("seed-file", "", "file with the seed phrase (default: stdin)")
	passFile := fs.String("passphrase-file", "", "file with the optional BIP39 passphrase")
	if err := fs.Parse(args); err != nil {
		return err
	}
	mnemonic, pass, err := readSecret(stdin, *seedFile, *passFile)
	if err != nil {
		return err
	}
	seed, err := mnemonicSeed(mnemonic, pass)
	if err != nil {
		return err
	}
	acct, err := accountKey(seed, uint32(*account))
	if err != nil {
		return err
	}
	xpub := acct.neuter().String()
	fmt.Fprintf(out, "Account m/44'/60'/%d' extended public key (TELESRV_CRYPTOPAY_XPUB):\n%s\n\n", *account, xpub)
	fmt.Fprintln(out, "Deposit addresses the server will use (m/44'/60'/"+fmt.Sprint(*account)+"'/0/<i>):")
	return printAddresses(out, xpub, 0, *count)
}

func cmdAddresses(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("addresses", flag.ContinueOnError)
	xpub := fs.String("xpub", "", "account xpub (as in TELESRV_CRYPTOPAY_XPUB)")
	from := fs.Int("from", 0, "first index")
	count := fs.Int("count", 20, "how many")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return printAddresses(out, *xpub, *from, *count)
}

func externalChain(xpub string) (*hdkey.ExtendedPublicKey, error) {
	k, err := hdkey.Parse(xpub)
	if err != nil {
		return nil, err
	}
	chain, _, err := hdkey.ExternalChain(k)
	return chain, err
}

func deriveAddress(chain *hdkey.ExtendedPublicKey, i int) (string, error) {
	c, err := chain.Child(uint32(i))
	if err != nil {
		return "", err
	}
	return hdkey.EthereumAddress(c.PublicKey()), nil
}

func printAddresses(out io.Writer, xpub string, from, count int) error {
	chain, err := externalChain(xpub)
	if err != nil {
		return err
	}
	if from < 0 || count < 0 || from+count > 1_000_000 {
		return errors.New("bad -from/-count")
	}
	for i := from; i < from+count; i++ {
		addr, err := deriveAddress(chain, i)
		if err != nil {
			fmt.Fprintf(out, "%6d  (invalid child, skipped)\n", i)
			continue
		}
		fmt.Fprintf(out, "%6d  %s\n", i, addr)
	}
	return nil
}

// ---------------------------------------------------------------------------
// plan
// ---------------------------------------------------------------------------

// Plan is what "plan" writes and "sign" reads (evm.Plan). It holds no secret.
type Plan = evm.Plan

func cmdPlan(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	xpub := fs.String("xpub", "", "account xpub (as in TELESRV_CRYPTOPAY_XPUB)")
	rpcURL := fs.String("rpc", "", "JSON-RPC endpoint")
	to := fs.String("to", "", "destination address (your own wallet)")
	chainID := fs.Uint64("chain-id", 0, "expected chain id (Sepolia 11155111, Ethereum 1)")
	from := fs.Int("from", 0, "first index to check")
	count := fs.Int("count", 100, "how many indexes to check (the admin panel shows how many invoices exist)")
	token := fs.String("token", "", "optional ERC-20s to sweep: SYMBOL:0xcontract:decimals[,SYMBOL:0xcontract:decimals...]")
	gasGwei := fs.Float64("gas-price-gwei", 0, "gas price override in gwei (default: node price + 20%)")
	outFile := fs.String("out", "plan.json", "where to write the plan")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := evm.AddressBytes(*to); err != nil {
		return errors.New("-to must be a 0x address")
	}
	if *rpcURL == "" || *chainID == 0 {
		return errors.New("-rpc and -chain-id are required")
	}
	if *from < 0 || *count < 0 || *from+*count > 1_000_000 {
		return errors.New("bad -from/-count")
	}
	chain, err := externalChain(*xpub)
	if err != nil {
		return err
	}
	tokens, err := parseTokenFlag(*token)
	if err != nil {
		return err
	}
	var sources []evm.SweepSource
	for i := *from; i < *from+*count; i++ {
		addr, err := deriveAddress(chain, i)
		if err != nil {
			continue
		}
		sources = append(sources, evm.SweepSource{Index: int64(i), Address: addr})
	}
	var opts evm.PlanOptions
	if *gasGwei > 0 {
		opts.GasPrice, _ = new(big.Float).Mul(big.NewFloat(*gasGwei), big.NewFloat(1e9)).Int(nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	plan, err := evm.PlanSweep(ctx, evm.NewClient(*rpcURL, 30*time.Second), *chainID, *to, sources, tokens, opts)
	if err != nil {
		return err
	}
	plan.XPub = *xpub
	txs, notes, err := evm.BuildTransfers(plan)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%d address(es) hold funds; %d transaction(s) to sign.\n", len(plan.Addresses), len(txs))
	for _, n := range notes {
		fmt.Fprintln(out, "  note:", n)
	}
	b, _ := json.MarshalIndent(plan, "", "  ")
	if err := os.WriteFile(*outFile, b, 0o644); err != nil {
		return err
	}
	fmt.Fprintln(out, "Plan written to", *outFile, "-- copy it to the offline machine and run: cryptopay-sweep sign -plan", *outFile)
	return nil
}

// parseTokenFlag parses "SYMBOL:0xcontract:decimals,...".
func parseTokenFlag(s string) ([]evm.PlanToken, error) {
	var out []evm.PlanToken
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		f := strings.Split(item, ":")
		var dec int
		if len(f) != 3 {
			return nil, errors.New("-token must be SYMBOL:0xcontract:decimals")
		}
		if _, err := evm.AddressBytes(f[1]); err != nil {
			return nil, errors.New("-token must be SYMBOL:0xcontract:decimals")
		}
		if _, err := fmt.Sscan(f[2], &dec); err != nil || dec < 0 || dec > 36 {
			return nil, errors.New("-token decimals")
		}
		out = append(out, evm.PlanToken{Symbol: f[0], Contract: strings.ToLower(f[1]), Decimals: dec, Gas: evm.DefaultTokenGas})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// sign / broadcast
// ---------------------------------------------------------------------------

// Signed is what "sign" writes and "broadcast" reads.
type Signed struct {
	ChainID uint64     `json:"chain_id"`
	Txs     []SignedTx `json:"transactions"`
}

// SignedTx is one raw signed transaction.
type SignedTx struct {
	Index int64  `json:"index"`
	From  string `json:"from"`
	What  string `json:"what"`
	Hash  string `json:"hash"`
	Raw   string `json:"raw"`
}

func signPlan(p Plan, mnemonic, passphrase string) (Signed, error) {
	p.Normalize()
	seed, err := mnemonicSeed(mnemonic, passphrase)
	if err != nil {
		return Signed{}, err
	}
	xpubKey, err := hdkey.Parse(p.XPub)
	if err != nil {
		return Signed{}, err
	}
	if xpubKey.Depth != 3 {
		return Signed{}, errors.New("sign needs the depth-3 account xpub in the plan (m/44'/60'/<account>')")
	}
	account := xpubKey.ChildNumber - hdkey.HardenedOffset
	acct, err := accountKey(seed, account)
	if err != nil {
		return Signed{}, err
	}
	if acct.neuter().String() != p.XPub {
		return Signed{}, errors.New("this seed phrase (or passphrase) does not belong to the plan's xpub -- nothing was signed")
	}
	external, err := acct.childKey(0)
	if err != nil {
		return Signed{}, err
	}
	txs, _, err := evm.BuildTransfers(p)
	if err != nil {
		return Signed{}, err
	}
	out := Signed{ChainID: p.ChainID}
	for _, t := range txs {
		if t.Index < 0 || t.Index >= int64(hdkey.HardenedOffset) {
			return Signed{}, fmt.Errorf("index %d out of range -- nothing was signed", t.Index)
		}
		k, err := external.childKey(uint32(t.Index))
		if err != nil {
			return Signed{}, err
		}
		if !strings.EqualFold(k.address(), t.From) {
			return Signed{}, fmt.Errorf("index %d: derived %s, plan says %s -- nothing was signed", t.Index, k.address(), t.From)
		}
		raw, hash := signTx(t.Tx, k.key, p.ChainID)
		out.Txs = append(out.Txs, SignedTx{Index: t.Index, From: t.From, What: t.What,
			Hash: "0x" + hex.EncodeToString(hash), Raw: "0x" + hex.EncodeToString(raw)})
	}
	return out, nil
}

func cmdSign(args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	planFile := fs.String("plan", "plan.json", "plan written by the plan subcommand")
	seedFile := fs.String("seed-file", "", "file with the seed phrase (default: stdin)")
	passFile := fs.String("passphrase-file", "", "file with the optional BIP39 passphrase")
	outFile := fs.String("out", "signed.json", "where to write the signed transactions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(*planFile)
	if err != nil {
		return err
	}
	var p Plan
	if err := json.Unmarshal(b, &p); err != nil {
		return fmt.Errorf("read plan: %w", err)
	}
	mnemonic, pass, err := readSecret(stdin, *seedFile, *passFile)
	if err != nil {
		return err
	}
	signed, err := signPlan(p, mnemonic, pass)
	if err != nil {
		return err
	}
	for _, t := range signed.Txs {
		fmt.Fprintf(out, "index %d %s -> %s: %s  (%s)\n", t.Index, t.From, p.To, t.What, t.Hash)
	}
	b, _ = json.MarshalIndent(signed, "", "  ")
	if err := os.WriteFile(*outFile, b, 0o644); err != nil {
		return err
	}
	fmt.Fprintln(out, "Signed transactions written to", *outFile, "(no key material in it).")
	return nil
}

func cmdBroadcast(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("broadcast", flag.ContinueOnError)
	signedFile := fs.String("signed", "signed.json", "file written by the sign subcommand")
	rpcURL := fs.String("rpc", "", "JSON-RPC endpoint")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(*signedFile)
	if err != nil {
		return err
	}
	var s Signed
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	rpc := evm.NewClient(*rpcURL, 30*time.Second)
	id, err := rpc.ChainID(ctx)
	if err != nil {
		return err
	}
	if id != s.ChainID {
		return fmt.Errorf("the endpoint serves chain %d, the transactions are for %d", id, s.ChainID)
	}
	failed := 0
	for _, t := range s.Txs {
		hash, err := rpc.SendRawTransaction(ctx, t.Raw)
		if err != nil {
			failed++
			fmt.Fprintf(out, "index %d: %v\n", t.Index, err)
			continue
		}
		fmt.Fprintf(out, "index %d: sent %s\n", t.Index, hash)
	}
	if failed > 0 {
		return fmt.Errorf("%d transaction(s) failed", failed)
	}
	return nil
}
