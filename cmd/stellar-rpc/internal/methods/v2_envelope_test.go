package methods

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stellar/go-stellar-sdk/keypair"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	proto "github.com/stellar/go-stellar-sdk/protocols/stellarcore"
	"github.com/stellar/go-stellar-sdk/support/log"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar/stellar-rpc/cmd/stellar-rpc/internal/host"
	"github.com/stellar/stellar-rpc/cmd/stellar-rpc/internal/rpcv1/sqlitedb"
	"github.com/stellar/stellar-rpc/cmd/stellar-rpc/internal/v2env"
	"github.com/stellar/stellar-rpc/cmd/stellar-rpc/internal/xdr2json"
)

func v2BaseTx() xdr.Transaction {
	return xdr.Transaction{
		Fee:           100,
		SeqNum:        7,
		SourceAccount: xdr.MustMuxedAddress(keypair.MustRandom().Address()),
	}
}

func v2Result(c v2env.Case) xdr.TransactionResultPair {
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
					Result: xdr.InnerTransactionResultResult{Code: xdr.TransactionResultCodeTxSuccess, Results: &opResults},
				},
			},
		}
	}
	return xdr.TransactionResultPair{TransactionHash: c.OuterHash, Result: result}
}

// v2Ledger holds every case in one ledger.
func v2Ledger(seq uint32, cases []v2env.Case) xdr.LedgerCloseMeta {
	var envelopes []xdr.TransactionEnvelope
	for _, c := range cases {
		envelopes = append(envelopes, c.Envelope)
	}
	first := singleTxLedger(seq, envelopes[0], xdr.TransactionResultMetaV1{
		TxApplyProcessing: xdr.TransactionMeta{V: 3, V3: &xdr.TransactionMetaV3{}, Operations: &[]xdr.OperationMeta{}},
		Result:            v2Result(cases[0]),
	})
	component := (*first.V2.TxSet.V1TxSet.Phases[0].V0Components)[0].TxsMaybeDiscountedFee
	component.Txs = envelopes
	first.V2.TxProcessing = nil
	for _, c := range cases {
		first.V2.TxProcessing = append(first.V2.TxProcessing, xdr.TransactionResultMetaV1{
			TxApplyProcessing: xdr.TransactionMeta{V: 3, V3: &xdr.TransactionMetaV3{}, Operations: &[]xdr.OperationMeta{}},
			Result:            v2Result(c),
		})
	}
	return first
}

func TestSendTransactionV2EnvelopeHash(t *testing.T) {
	handler := NewSendTransactionHandler(host.MakeNoOpDaemon(), quietLogger(), &ConstantLedgerReader{}, passphrase)
	for _, c := range v2env.Cases(v2BaseTx(), passphrase) {
		t.Run(c.Name, func(t *testing.T) {
			b64, err := xdr.MarshalBase64(c.Envelope)
			require.NoError(t, err)
			resp, err := handler(t.Context(), jsonRPCRequest(t, protocol.SendTransactionMethodName,
				protocol.SendTransactionRequest{Transaction: b64}))
			require.NoError(t, err)
			require.Equal(t, protocol.SendTransactionResponse{
				Status: proto.TXStatusPending,
				Hash:   hex.EncodeToString(c.OuterHash[:]),
			}, resp)
		})
	}
}

func TestGetTransactionV2Envelopes(t *testing.T) {
	cases := v2env.Cases(v2BaseTx(), passphrase)
	txStore := sqlitedb.NewMockTransactionStore(passphrase)
	ledgerReader := sqlitedb.NewMockLedgerReader(txStore)
	require.NoError(t, txStore.InsertTransactions(v2Ledger(5, cases)))

	for _, c := range cases {
		wantB64, err := xdr.MarshalBase64(c.Envelope)
		require.NoError(t, err)
		wantRaw, err := c.Envelope.MarshalBinary()
		require.NoError(t, err)
		t.Run(c.Name, func(t *testing.T) {
			hash := hex.EncodeToString(c.OuterHash[:])
			resp, err := GetTransaction(t.Context(), nil, txStore, ledgerReader,
				protocol.GetTransactionRequest{Hash: hash})
			require.NoError(t, err)
			require.Equal(t, protocol.TransactionStatusSuccess, resp.Status)
			require.Equal(t, c.FeeBump, resp.FeeBump)
			require.Equal(t, wantB64, resp.EnvelopeXDR)

			resp, err = GetTransaction(t.Context(), nil, txStore, ledgerReader,
				protocol.GetTransactionRequest{Hash: hash, Format: protocol.FormatJSON})
			require.NoError(t, err)
			back, err := xdr2json.ConvertJSON(xdr.TransactionEnvelope{}, resp.EnvelopeJSON)
			require.NoError(t, err)
			require.Equal(t, wantRaw, back)
		})
	}
}

func TestGetTransactionsV2Envelopes(t *testing.T) {
	cases := v2env.Cases(v2BaseTx(), NetworkPassphrase)
	testDB := NewTestDB(t)
	lcm := v2Ledger(1, cases)
	tx, err := sqlitedb.NewReadWriter(log.DefaultLogger, testDB, host.MakeNoOpDaemon(), 100, NetworkPassphrase).
		NewTx(t.Context())
	require.NoError(t, err)
	require.NoError(t, tx.LedgerWriter().InsertLedger(lcm))
	require.NoError(t, tx.Commit(lcm, nil))

	handler := transactionsRPCHandler{
		ledgerReader:      sqlitedb.NewLedgerReader(testDB),
		maxLimit:          100,
		defaultLimit:      10,
		networkPassphrase: NetworkPassphrase,
	}
	for _, format := range []string{"", protocol.FormatJSON} {
		resp, err := handler.getTransactionsByLedgerSequence(t.Context(),
			protocol.GetTransactionsRequest{StartLedger: 1, Format: format})
		require.NoError(t, err)
		require.Len(t, resp.Transactions, len(cases))
		for i, c := range cases {
			got := resp.Transactions[i]
			require.Equal(t, hex.EncodeToString(c.OuterHash[:]), got.TransactionHash, c.Name)
			require.Equal(t, c.FeeBump, got.FeeBump, c.Name)
			wantRaw, err := c.Envelope.MarshalBinary()
			require.NoError(t, err)
			if format == "" {
				wantB64, err := xdr.MarshalBase64(c.Envelope)
				require.NoError(t, err)
				require.Equal(t, wantB64, got.EnvelopeXDR, c.Name)
				continue
			}
			back, err := xdr2json.ConvertJSON(xdr.TransactionEnvelope{}, got.EnvelopeJSON)
			require.NoError(t, err)
			require.Equal(t, wantRaw, back, c.Name)
		}
	}
}

func TestReadSimulationInputV2Envelopes(t *testing.T) {
	addr := xdr.ScAddress{
		Type:      xdr.ScAddressTypeScAddressTypeAccount,
		AccountId: xdr.MustAddressPtr(keypair.MustRandom().Address()),
	}
	wasm := []byte{1}
	tx := v2BaseTx()
	tx.Operations = []xdr.Operation{{Body: xdr.OperationBody{
		Type: xdr.OperationTypeInvokeHostFunction,
		InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{
			HostFunction: xdr.HostFunction{
				Type: xdr.HostFunctionTypeHostFunctionTypeUploadContractWasm, Wasm: &wasm,
			},
			Auth: []xdr.SorobanAuthorizationEntry{{
				Credentials: xdr.SorobanCredentials{Type: xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount},
				RootInvocation: xdr.SorobanAuthorizedInvocation{
					Function: xdr.SorobanAuthorizedFunction{
						Type:       xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn,
						ContractFn: &xdr.InvokeContractArgs{ContractAddress: addr, FunctionName: "f"},
					},
				},
			}},
		},
	}}}
	tx.Ext = xdr.TransactionExt{V: 1, SorobanData: &xdr.SorobanTransactionData{}}

	for _, c := range v2env.Cases(tx, passphrase) {
		t.Run(c.Name, func(t *testing.T) {
			b64, err := xdr.MarshalBase64(c.Envelope)
			require.NoError(t, err)
			in, err := readSimulationInput(b64)
			require.NoError(t, err)
			require.Equal(t, 1, in.opCount)
			require.Equal(t, xdr.MemoTypeMemoNone, in.memoType)
			require.Equal(t, xdr.OperationTypeInvokeHostFunction, in.opType)
			require.True(t, in.hasAuth)
			require.NotNil(t, in.footprint)
		})
	}
}
