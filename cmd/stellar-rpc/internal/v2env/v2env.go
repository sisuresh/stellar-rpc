// Package v2env builds CAP-0091 V2 transaction envelopes for tests.
package v2env

import (
	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Case is a V2 envelope with the hashes it must have: the CAP leaves hashing
// unchanged, so they equal those of the V1 / legacy fee-bump equivalents.
type Case struct {
	Name      string
	Envelope  xdr.TransactionEnvelope
	OuterHash xdr.Hash
	InnerHash xdr.Hash // zero unless FeeBump
	FeeBump   bool
}

func signatures(hash xdr.Hash) []xdr.TransactionSignature {
	kp := keypair.MustRandom()
	sig, err := kp.Sign(hash[:])
	if err != nil {
		panic(err)
	}
	scope, err := xdr.NewSignatureScope(0)
	if err != nil {
		panic(err)
	}
	keyed := xdr.Ed25519KeyedSignature{Ed25519: *xdr.MustAddress(kp.Address()).Ed25519, Scope: scope}
	copy(keyed.Signature[:], sig)
	mlDsa := xdr.MlDsa65Signature{KeyId: hash, Scope: scope}
	copy(mlDsa.Signature[:], sig)
	return []xdr.TransactionSignature{
		{
			Type:   xdr.TransactionSignatureTypeTxSignatureLegacy,
			Legacy: &xdr.DecoratedSignature{Hint: xdr.SignatureHint{1, 2, 3, 4}, Signature: sig},
		},
		{Type: xdr.TransactionSignatureTypeTxSignatureEd25519, Ed25519: &keyed},
		{Type: xdr.TransactionSignatureTypeTxSignatureMlDsa65, MlDsa65: &mlDsa},
	}
}

func hash(env xdr.TransactionEnvelope, passphrase string) xdr.Hash {
	h, err := network.HashTransactionInEnvelope(env, passphrase)
	if err != nil {
		panic(err)
	}
	return h
}

// Cases returns one V2 envelope and three fee-bump envelopes (V2 outer with a
// V1 or V2 inner, V1 outer with a V2 inner), each over its own copy of tx
// (sequence number offset per case) so no two cases share a hash.
func Cases(tx xdr.Transaction, passphrase string) []Case {
	build := func(i int, name string, innerType xdr.EnvelopeType, feeBump, v2Outer bool) Case {
		tx := tx
		tx.SeqNum += xdr.SequenceNumber(i)
		v1 := xdr.TransactionV1Envelope{Tx: tx}
		innerHash := hash(xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &v1}, passphrase)
		v2 := &xdr.TransactionV2Envelope{Tx: tx, Signatures: signatures(innerHash)}
		if !feeBump {
			return Case{
				Name:      name,
				Envelope:  xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTxV2, V2: v2},
				OuterHash: innerHash,
			}
		}
		fb := xdr.FeeBumpTransaction{
			FeeSource: xdr.MustMuxedAddress(keypair.MustRandom().Address()),
			Fee:       xdr.Int64(tx.Fee) * 2,
			InnerTx:   xdr.FeeBumpTransactionInnerTx{Type: innerType},
		}
		if innerType == xdr.EnvelopeTypeEnvelopeTypeTxV2 {
			fb.InnerTx.V2 = v2
		} else {
			fb.InnerTx.V1 = &v1
		}
		env := xdr.TransactionEnvelope{
			Type:    xdr.EnvelopeTypeEnvelopeTypeTxFeeBump,
			FeeBump: &xdr.FeeBumpTransactionEnvelope{Tx: fb},
		}
		outer := hash(env, passphrase)
		if v2Outer {
			env = xdr.TransactionEnvelope{
				Type:      xdr.EnvelopeTypeEnvelopeTypeTxFeeBumpV2,
				FeeBumpV2: &xdr.FeeBumpTransactionV2Envelope{Tx: fb, Signatures: signatures(outer)},
			}
		}
		return Case{Name: name, Envelope: env, OuterHash: outer, InnerHash: innerHash, FeeBump: true}
	}
	return []Case{
		build(0, "v2", xdr.EnvelopeTypeEnvelopeTypeTxV2, false, false),
		build(1, "fee_bump_v2_inner_v1", xdr.EnvelopeTypeEnvelopeTypeTx, true, true),
		build(2, "fee_bump_v2_inner_v2", xdr.EnvelopeTypeEnvelopeTypeTxV2, true, true),
		build(3, "fee_bump_inner_v2", xdr.EnvelopeTypeEnvelopeTypeTxV2, true, false),
	}
}
