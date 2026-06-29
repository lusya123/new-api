package thirdpay

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	DefaultSignType   = "MD5"
	DefaultWechatType = "1"
	DefaultAlipayType = "2"

	MethodAlipay = "thirdpay_alipay"
	MethodWechat = "thirdpay_wxpay"

	CallbackSuccess = "success"
	CallbackFail    = "fail"
	TradeSuccess    = "SUCCESS"
)

var (
	ErrConfigInvalid    = errors.New("thirdpay config invalid")
	ErrRequestFailed    = errors.New("thirdpay request failed")
	ErrResponseInvalid  = errors.New("thirdpay response invalid")
	ErrSignatureInvalid = errors.New("thirdpay signature invalid")
	ErrPaymentMethod    = errors.New("thirdpay payment method invalid")
)

type Config struct {
	CreateOrderURL string
	SelectOrderURL string
	MerchantID     string
	MerchantKey    string
	Reserve        string
	NotifyURL      string
	AlipayType     string
	WechatType     string
	Body           string
}

type CreateInput struct {
	OrderNo       string
	Amount        string
	Subject       string
	Body          string
	Extra         string
	PaymentMethod string
	ClientIP      string
	NotifyURL     string
}

type CreateResult struct {
	PayURL    string
	QRCode    string
	URLScheme string
	Submit    string
	Raw       map[string]interface{}
}

func (c *Config) Normalize() {
	c.CreateOrderURL = strings.TrimSpace(c.CreateOrderURL)
	c.SelectOrderURL = strings.TrimSpace(c.SelectOrderURL)
	c.MerchantID = strings.TrimSpace(c.MerchantID)
	c.MerchantKey = strings.TrimSpace(c.MerchantKey)
	c.Reserve = strings.TrimSpace(c.Reserve)
	c.NotifyURL = strings.TrimSpace(c.NotifyURL)
	c.AlipayType = strings.TrimSpace(c.AlipayType)
	if c.AlipayType == "" {
		c.AlipayType = DefaultAlipayType
	}
	c.WechatType = strings.TrimSpace(c.WechatType)
	if c.WechatType == "" {
		c.WechatType = DefaultWechatType
	}
	c.Body = strings.TrimSpace(c.Body)
}

func ValidateConfig(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("%w: config is nil", ErrConfigInvalid)
	}
	if strings.TrimSpace(cfg.CreateOrderURL) == "" {
		return fmt.Errorf("%w: create_order_url is required", ErrConfigInvalid)
	}
	if strings.TrimSpace(cfg.MerchantID) == "" {
		return fmt.Errorf("%w: merchant_id is required", ErrConfigInvalid)
	}
	if strings.TrimSpace(cfg.MerchantKey) == "" {
		return fmt.Errorf("%w: merchant_key is required", ErrConfigInvalid)
	}
	if strings.TrimSpace(cfg.Reserve) == "" {
		return fmt.Errorf("%w: reserve is required", ErrConfigInvalid)
	}
	if strings.TrimSpace(cfg.NotifyURL) == "" {
		return fmt.Errorf("%w: notify_url is required", ErrConfigInvalid)
	}
	return nil
}

func IsThirdPayMethod(method string) bool {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case MethodAlipay, MethodWechat:
		return true
	default:
		return false
	}
}

func ResolvePayType(cfg *Config, method string) string {
	if cfg == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(method)) {
	case MethodAlipay:
		return strings.TrimSpace(cfg.AlipayType)
	case MethodWechat:
		return strings.TrimSpace(cfg.WechatType)
	default:
		return ""
	}
}

func CreatePayment(ctx context.Context, cfg *Config, input CreateInput) (*CreateResult, error) {
	if cfg == nil {
		return nil, ErrConfigInvalid
	}
	if strings.TrimSpace(input.OrderNo) == "" || strings.TrimSpace(input.Amount) == "" {
		return nil, ErrConfigInvalid
	}
	payType := ResolvePayType(cfg, input.PaymentMethod)
	if payType == "" {
		return nil, ErrPaymentMethod
	}
	clientIP := strings.TrimSpace(input.ClientIP)
	if clientIP == "" {
		clientIP = "127.0.0.1"
	}
	notifyURL := strings.TrimSpace(input.NotifyURL)
	if notifyURL == "" {
		notifyURL = strings.TrimSpace(cfg.NotifyURL)
	}
	if notifyURL == "" {
		return nil, ErrConfigInvalid
	}
	subject := strings.TrimSpace(input.Subject)
	if subject == "" {
		subject = strings.TrimSpace(input.OrderNo)
	}
	body := strings.TrimSpace(input.Body)
	if body == "" {
		body = strings.TrimSpace(cfg.Body)
	}
	if len([]rune(body)) > 50 {
		body = string([]rune(body)[:50])
	}

	params := map[string]string{
		"mch_id":       strings.TrimSpace(cfg.MerchantID),
		"type":         payType,
		"notify_url":   notifyURL,
		"out_trade_no": strings.TrimSpace(input.OrderNo),
		"subject":      subject,
		"body":         body,
		"extra":        strings.TrimSpace(input.Extra),
		"amount":       strings.TrimSpace(input.Amount),
		"ip":           clientIP,
	}
	params["sign"] = SignParams(params, cfg.MerchantKey)
	params["sign_type"] = DefaultSignType

	bodyBytes, err := postForm(ctx, cfg.CreateOrderURL, params, cfg.Reserve)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRequestFailed, err)
	}
	raw, err := decodeResponse(bodyBytes)
	if err != nil {
		return nil, err
	}
	code, ok := numberCode(raw["code"])
	if !ok || code != 200 {
		return nil, fmt.Errorf("%w: %s", ErrResponseInvalid, strings.TrimSpace(getString(raw, "msg")))
	}
	resultMap := getMap(raw, "result")
	result := &CreateResult{
		PayURL:    strings.TrimSpace(getString(resultMap, "pay_url")),
		QRCode:    strings.TrimSpace(pickString(resultMap, "qr_code", "qr_code ")),
		URLScheme: strings.TrimSpace(getString(resultMap, "url_scheme")),
		Submit:    strings.TrimSpace(getString(resultMap, "submit")),
		Raw:       raw,
	}
	if result.PayURL == "" {
		result.PayURL = result.URLScheme
	}
	if result.PayURL == "" && result.Submit != "" {
		result.PayURL = buildSubmitDataURL(result.Submit)
	}
	if result.PayURL == "" {
		return nil, fmt.Errorf("%w: payment url is empty", ErrResponseInvalid)
	}
	return result, nil
}

func VerifyCallback(cfg *Config, form map[string][]string) error {
	if cfg == nil {
		return ErrConfigInvalid
	}
	sign := strings.TrimSpace(firstValue(form, "sign"))
	if sign == "" {
		return ErrSignatureInvalid
	}
	params := make(map[string]string, len(form))
	for key, values := range form {
		if len(values) > 0 {
			params[key] = values[0]
		}
	}
	expected := SignParams(params, cfg.MerchantKey)
	if !strings.EqualFold(sign, expected) {
		return ErrSignatureInvalid
	}
	return nil
}

func SignParams(params map[string]string, merchantKey string) string {
	return md5Hex(buildSignContent(params) + strings.TrimSpace(merchantKey))
}

func buildSignContent(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key, value := range params {
		key = strings.TrimSpace(key)
		if key == "" || key == "sign" || key == "sign_type" {
			continue
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+strings.TrimSpace(params[key]))
	}
	return strings.Join(parts, "&")
}

func postForm(ctx context.Context, endpoint string, params map[string]string, reserve string) ([]byte, error) {
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(endpoint), strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if reserve = strings.TrimSpace(reserve); reserve != "" {
		req.Header.Set("reserve", reserve)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("status=%d body=%s", resp.StatusCode, string(respBody))
	}
	return respBody, nil
}

func decodeResponse(body []byte) (map[string]interface{}, error) {
	var raw map[string]interface{}
	if err := common.DecodeJson(strings.NewReader(string(body)), &raw); err != nil {
		return nil, fmt.Errorf("%w: decode response failed", ErrResponseInvalid)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty response", ErrResponseInvalid)
	}
	return raw, nil
}

func getMap(raw map[string]interface{}, key string) map[string]interface{} {
	if raw == nil {
		return nil
	}
	if value, ok := raw[key].(map[string]interface{}); ok {
		return value
	}
	return nil
}

func getString(raw map[string]interface{}, key string) string {
	if raw == nil {
		return ""
	}
	value, ok := raw[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%v", v)
	case int:
		return fmt.Sprintf("%d", v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func pickString(raw map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(getString(raw, key)); value != "" {
			return value
		}
	}
	return ""
}

func numberCode(value interface{}) (int, bool) {
	switch v := value.(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case string:
		if strings.TrimSpace(v) == "" {
			return 0, false
		}
		var parsed int
		if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &parsed); err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func firstValue(form map[string][]string, key string) string {
	if values, ok := form[key]; ok && len(values) > 0 {
		return values[0]
	}
	return ""
}

func md5Hex(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func buildSubmitDataURL(submit string) string {
	html := "<!doctype html><html><head><meta charset=\"utf-8\"></head><body>" + submit + "<script>if(document.forms.length){document.forms[0].submit();}</script></body></html>"
	return "data:text/html;charset=utf-8," + url.QueryEscape(html)
}
