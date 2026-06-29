package thirdpay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignParamsSortsAndFilters(t *testing.T) {
	params := map[string]string{
		"mch_id":       "5000",
		"type":         "1",
		"amount":       "1",
		"out_trade_no": "test_0123456789",
		"notify_url":   "https://www.baidu.com",
		"subject":      "test",
		"ip":           "127.0.0.1",
		"body":         "",
		"sign_type":    "MD5",
		"sign":         "ignored",
	}
	got := SignParams(params, "xxxxxxxx")
	assert.Equal(t, "584a56b8e3a2634b3b8009f362e59b46", got)
}

func TestCreatePaymentPostsSignedThirdPayOrder(t *testing.T) {
	var received map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "reserve-token", r.Header.Get("reserve"))
		require.NoError(t, r.ParseForm())
		received = map[string]string{}
		for key := range r.PostForm {
			received[key] = r.PostForm.Get(key)
		}
		assert.Equal(t, SignParams(received, "secret"), received["sign"])
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"result":{"pay_url":"https://pay.example.com/order/1","qr_code":"qr-content"}}`))
	}))
	defer server.Close()

	cfg := &Config{
		CreateOrderURL: server.URL,
		MerchantID:     "mch_123",
		MerchantKey:    "secret",
		Reserve:        "reserve-token",
		NotifyURL:      "https://api.example.com/api/user/thirdpay/notify",
	}
	cfg.Normalize()
	require.NoError(t, ValidateConfig(cfg))

	result, err := CreatePayment(context.Background(), cfg, CreateInput{
		OrderNo:       "USR1NOabc",
		Amount:        "1.23",
		Subject:       "TUC10",
		Body:          "TUC10",
		Extra:         "payment_id=1",
		PaymentMethod: MethodAlipay,
		ClientIP:      "127.0.0.1",
	})

	require.NoError(t, err)
	assert.Equal(t, "https://pay.example.com/order/1", result.PayURL)
	assert.Equal(t, "qr-content", result.QRCode)
	assert.Equal(t, "mch_123", received["mch_id"])
	assert.Equal(t, DefaultAlipayType, received["type"])
	assert.Equal(t, "USR1NOabc", received["out_trade_no"])
	assert.Equal(t, DefaultSignType, received["sign_type"])
}

func TestCreatePaymentRejectsSuccessWithoutPaymentURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"result":{"qr_code":"qr-content"}}`))
	}))
	defer server.Close()

	cfg := &Config{
		CreateOrderURL: server.URL,
		MerchantID:     "mch_123",
		MerchantKey:    "secret",
		Reserve:        "reserve-token",
		NotifyURL:      "https://api.example.com/api/user/thirdpay/notify",
	}
	cfg.Normalize()

	result, err := CreatePayment(context.Background(), cfg, CreateInput{
		OrderNo:       "USR1NOabc",
		Amount:        "1.23",
		PaymentMethod: MethodAlipay,
	})

	require.ErrorIs(t, err, ErrResponseInvalid)
	assert.Nil(t, result)
}

func TestVerifyCallback(t *testing.T) {
	cfg := &Config{MerchantKey: "secret"}
	form := map[string][]string{
		"out_trade_no": {"USR1NOabc"},
		"sys_sn":       {"SYS123"},
		"status":       {TradeSuccess},
		"amount":       {"1.23"},
	}
	form["sign"] = []string{SignParams(map[string]string{
		"out_trade_no": "USR1NOabc",
		"sys_sn":       "SYS123",
		"status":       TradeSuccess,
		"amount":       "1.23",
	}, "secret")}

	require.NoError(t, VerifyCallback(cfg, form))
	form["amount"] = []string{"2.00"}
	require.ErrorIs(t, VerifyCallback(cfg, form), ErrSignatureInvalid)
}
