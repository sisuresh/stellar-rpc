package sqlitedb

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/support/log"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar/stellar-rpc/cmd/stellar-rpc/internal/host"
	"github.com/stellar/stellar-rpc/cmd/stellar-rpc/internal/v2env"
)

func v2Ledger(seq uint32, cases []v2env.Case) xdr.LedgerCloseMeta {
	var envelopes []xdr.TransactionEnvelope
	var processing []xdr.TransactionResultMetaV1
	for _, c := range cases {
		opResults := []xdr.OperationResult{}
		result := xdr.TransactionResult{
			FeeCharged: 100,
			Result:     xdr.TransactionResultResult{Code: xdr.TransactionResultCodeTxSuccess, Results: &opResults},
		}
		if c.FeeBump {
			result.Result = xdr.TransactionResultResult{
				Code: xdr.TransactionResultCodeTxFeeBumpInnerSuccess,
				InnerResultPair: &xdr.InnerTransactionResultPair{
					TransactionHash: c.InnerHash,
					Result: xdr.InnerTransactionResult{
						Result: xdr.InnerTransactionResultResult{
							Code: xdr.TransactionResultCodeTxSuccess, Results: &opResults,
						},
					},
				},
			}
		}
		envelopes = append(envelopes, c.Envelope)
		processing = append(processing, xdr.TransactionResultMetaV1{
			TxApplyProcessing: xdr.TransactionMeta{V: 3, V3: &xdr.TransactionMetaV3{}, Operations: &[]xdr.OperationMeta{}},
			Result:            xdr.TransactionResultPair{TransactionHash: c.OuterHash, Result: result},
		})
	}
	components := []xdr.TxSetComponent{{
		Type:                  xdr.TxSetComponentTypeTxsetCompTxsMaybeDiscountedFee,
		TxsMaybeDiscountedFee: &xdr.TxSetComponentTxsMaybeDiscountedFee{Txs: envelopes},
	}}
	return xdr.LedgerCloseMeta{
		V: 2,
		V2: &xdr.LedgerCloseMetaV2{
			LedgerHeader: xdr.LedgerHeaderHistoryEntry{Header: xdr.LedgerHeader{
				ScpValue:  xdr.StellarValue{CloseTime: xdr.TimePoint(ledgerCloseTime(seq))},
				LedgerSeq: xdr.Uint32(seq),
			}},
			TxProcessing: processing,
			TxSet: xdr.GeneralizedTransactionSet{
				V: 1,
				V1TxSet: &xdr.TransactionSetV1{
					PreviousLedgerHash: xdr.Hash{1},
					Phases:             []xdr.TransactionPhase{{V: 0, V0Components: &components}},
				},
			},
		},
	}
}

func TestTransactionFoundV2Envelopes(t *testing.T) {
	db := NewTestDB(t)
	ctx := t.Context()
	tx := xdr.Transaction{
		Fee:           100,
		SeqNum:        1,
		SourceAccount: xdr.MustMuxedAddress(keypair.MustRandom().Address()),
	}
	cases := v2env.Cases(tx, passphrase)
	lcm := v2Ledger(1234, cases)

	write, err := NewReadWriter(log.DefaultLogger, db, host.MakeNoOpDaemon(), 10, passphrase).NewTx(ctx)
	require.NoError(t, err)
	require.NoError(t, write.LedgerWriter().InsertLedger(lcm))
	require.NoError(t, write.TransactionWriter().InsertTransactions(lcm))
	require.NoError(t, write.Commit(lcm, nil))

	reader := NewTransactionReader(log.DefaultLogger, db, passphrase)
	for i, c := range cases {
		want, err := c.Envelope.MarshalBinary()
		require.NoError(t, err)
		hashes := []xdr.Hash{c.OuterHash}
		if c.FeeBump {
			hashes = append(hashes, c.InnerHash)
		}
		for _, h := range hashes {
			got, err := reader.GetTransaction(ctx, h)
			require.NoError(t, err, c.Name)
			require.Equal(t, want, got.Envelope, c.Name)
			require.Equal(t, c.FeeBump, got.FeeBump, c.Name)
			require.EqualValues(t, i+1, got.ApplicationOrder, c.Name)
		}
	}
}
