package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	thirdpayservice "github.com/QuantumNous/new-api/service/thirdpay"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

func getThirdPayConfig(notifyPath string) *thirdpayservice.Config {
	notifyURL := strings.TrimSpace(setting.ThirdPayNotifyURL)
	if notifyURL == "" {
		notifyURL = strings.TrimRight(service.GetCallbackAddress(), "/") + notifyPath
	}
	cfg := &thirdpayservice.Config{
		CreateOrderURL: setting.ThirdPayCreateOrderURL,
		SelectOrderURL: setting.ThirdPaySelectOrderURL,
		MerchantID:     setting.ThirdPayMerchantID,
		MerchantKey:    setting.ThirdPayMerchantKey,
		Reserve:        setting.ThirdPayReserve,
		NotifyURL:      notifyURL,
		AlipayType:     setting.ThirdPayAlipayType,
		WechatType:     setting.ThirdPayWechatType,
		Body:           setting.ThirdPayBody,
	}
	cfg.Normalize()
	return cfg
}

func requestThirdPayTopUp(c *gin.Context, req EpayRequest, userId int, amount int64, payMoney float64) {
	cfg := getThirdPayConfig("/api/user/thirdpay/notify")
	if err := thirdpayservice.ValidateConfig(cfg); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 配置无效 user_id=%d payment_method=%s error=%q", userId, req.PaymentMethod, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "当前管理员未配置支付信息"})
		return
	}

	tradeNo := fmt.Sprintf("USR%dNO%s%d", userId, common.GetRandomString(6), time.Now().Unix())
	topUp := &model.TopUp{
		UserId:          userId,
		Amount:          amount,
		Money:           payMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderThirdPay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 创建充值订单失败 user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", userId, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "创建订单失败"})
		return
	}

	result, err := thirdpayservice.CreatePayment(c.Request.Context(), cfg, thirdpayservice.CreateInput{
		OrderNo:       tradeNo,
		Amount:        strconv.FormatFloat(payMoney, 'f', 2, 64),
		Subject:       fmt.Sprintf("TUC%d", req.Amount),
		Body:          fmt.Sprintf("TUC%d", req.Amount),
		Extra:         fmt.Sprintf("topup_id=%d", topUp.Id),
		PaymentMethod: req.PaymentMethod,
		ClientIP:      c.ClientIP(),
		NotifyURL:     cfg.NotifyURL,
	})
	if err != nil {
		_ = model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderThirdPay, common.TopUpStatusFailed)
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 拉起支付失败 user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", userId, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "拉起支付失败"})
		return
	}

	logger.LogInfo(c.Request.Context(), fmt.Sprintf("ThirdPay 充值订单创建成功 user_id=%d trade_no=%s payment_method=%s amount=%d money=%.2f pay_url=%q", userId, tradeNo, req.PaymentMethod, req.Amount, payMoney, result.PayURL))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"pay_url": result.PayURL,
			"qr_code": result.QRCode,
		},
		"url": result.PayURL,
	})
}

func subscriptionRequestThirdPay(c *gin.Context, req SubscriptionEpayPayRequest, plan *model.SubscriptionPlan) {
	userId := c.GetInt("id")
	if plan.MaxPurchasePerUser > 0 {
		count, err := model.CountUserSubscriptionsByPlan(userId, plan.Id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			common.ApiErrorMsg(c, "已达到该套餐购买上限")
			return
		}
	}

	cfg := getThirdPayConfig("/api/subscription/thirdpay/notify")
	if err := thirdpayservice.ValidateConfig(cfg); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 订阅配置无效 user_id=%d plan_id=%d payment_method=%s error=%q", userId, plan.Id, req.PaymentMethod, err.Error()))
		common.ApiErrorMsg(c, "当前管理员未配置支付信息")
		return
	}

	tradeNo := fmt.Sprintf("SUBUSR%dNO%s%d", userId, common.GetRandomString(6), time.Now().Unix())
	order := &model.SubscriptionOrder{
		UserId:          userId,
		PlanId:          plan.Id,
		Money:           plan.PriceAmount,
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderThirdPay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := order.Insert(); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 订阅订单创建失败 user_id=%d plan_id=%d trade_no=%s error=%q", userId, plan.Id, tradeNo, err.Error()))
		common.ApiErrorMsg(c, "创建订单失败")
		return
	}

	subject := fmt.Sprintf("SUB:%s", plan.Title)
	result, err := thirdpayservice.CreatePayment(c.Request.Context(), cfg, thirdpayservice.CreateInput{
		OrderNo:       tradeNo,
		Amount:        strconv.FormatFloat(plan.PriceAmount, 'f', 2, 64),
		Subject:       subject,
		Body:          subject,
		Extra:         fmt.Sprintf("subscription_order=%s", tradeNo),
		PaymentMethod: req.PaymentMethod,
		ClientIP:      c.ClientIP(),
		NotifyURL:     cfg.NotifyURL,
	})
	if err != nil {
		_ = model.ExpireSubscriptionOrder(tradeNo, model.PaymentProviderThirdPay)
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 订阅拉起支付失败 user_id=%d plan_id=%d trade_no=%s error=%q", userId, plan.Id, tradeNo, err.Error()))
		common.ApiErrorMsg(c, "拉起支付失败")
		return
	}

	logger.LogInfo(c.Request.Context(), fmt.Sprintf("ThirdPay 订阅订单创建成功 user_id=%d plan_id=%d trade_no=%s payment_method=%s money=%.2f pay_url=%q", userId, plan.Id, tradeNo, req.PaymentMethod, plan.PriceAmount, result.PayURL))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"pay_url": result.PayURL,
			"qr_code": result.QRCode,
		},
		"url": result.PayURL,
	})
}

func ThirdPayNotify(c *gin.Context) {
	handleThirdPayNotify(c, false)
}

func SubscriptionThirdPayNotify(c *gin.Context) {
	handleThirdPayNotify(c, true)
}

func handleThirdPayNotify(c *gin.Context, subscription bool) {
	form, err := parseThirdPayCallbackForm(c)
	if err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay webhook 表单解析失败 path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackFail))
		return
	}
	cfg := getThirdPayConfig("/api/user/thirdpay/notify")
	if subscription {
		cfg = getThirdPayConfig("/api/subscription/thirdpay/notify")
	}
	if err := thirdpayservice.ValidateConfig(cfg); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay webhook 配置无效 path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackFail))
		return
	}
	if err := thirdpayservice.VerifyCallback(cfg, form); err != nil {
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("ThirdPay webhook 验签失败 path=%q client_ip=%s trade_no=%s error=%q", c.Request.RequestURI, c.ClientIP(), firstThirdPayValue(form, "out_trade_no"), err.Error()))
		_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackFail))
		return
	}

	tradeNo := strings.TrimSpace(firstThirdPayValue(form, "out_trade_no"))
	status := strings.ToUpper(strings.TrimSpace(firstThirdPayValue(form, "status")))
	if tradeNo == "" {
		_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackFail))
		return
	}
	if status != thirdpayservice.TradeSuccess {
		logger.LogInfo(c.Request.Context(), fmt.Sprintf("ThirdPay webhook 非成功状态 trade_no=%s status=%s client_ip=%s", tradeNo, status, c.ClientIP()))
		_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackSuccess))
		return
	}

	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	payload := common.GetJsonString(flattenThirdPayForm(form))
	effectiveSubscription := subscription || strings.HasPrefix(tradeNo, "SUB")
	if effectiveSubscription {
		if err := model.CompleteSubscriptionOrder(tradeNo, payload, model.PaymentProviderThirdPay, thirdPayPaymentMethodFromForm(form)); err != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 订阅回调处理失败 trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
			_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackFail))
			return
		}
	} else if err := model.RechargeThirdPay(tradeNo, c.ClientIP(), thirdPayPaymentMethodFromForm(form)); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("ThirdPay 充值回调处理失败 trade_no=%s client_ip=%s error=%q", tradeNo, c.ClientIP(), err.Error()))
		_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackFail))
		return
	}

	logger.LogInfo(c.Request.Context(), fmt.Sprintf("ThirdPay webhook 处理成功 trade_no=%s status=%s subscription=%t client_ip=%s", tradeNo, status, effectiveSubscription, c.ClientIP()))
	_, _ = c.Writer.Write([]byte(thirdpayservice.CallbackSuccess))
}

func parseThirdPayCallbackForm(c *gin.Context) (map[string][]string, error) {
	if c.Request.Method == http.MethodPost {
		if err := c.Request.ParseForm(); err != nil {
			return nil, err
		}
		return map[string][]string(c.Request.Form), nil
	}
	return map[string][]string(c.Request.URL.Query()), nil
}

func firstThirdPayValue(form map[string][]string, key string) string {
	if values, ok := form[key]; ok && len(values) > 0 {
		return values[0]
	}
	return ""
}

func flattenThirdPayForm(form map[string][]string) map[string]string {
	result := make(map[string]string, len(form))
	for key, values := range form {
		if len(values) > 0 {
			result[key] = values[0]
		}
	}
	return result
}

func thirdPayPaymentMethodFromForm(form map[string][]string) string {
	switch strings.TrimSpace(firstThirdPayValue(form, "type")) {
	case "":
		return ""
	case strings.TrimSpace(setting.ThirdPayAlipayType):
		return thirdpayservice.MethodAlipay
	case strings.TrimSpace(setting.ThirdPayWechatType):
		return thirdpayservice.MethodWechat
	default:
		return ""
	}
}
