package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	proxystore "github.com/renaissance0721/vps-panel/panel/internal/proxy"
	subscriptionstore "github.com/renaissance0721/vps-panel/panel/internal/subscription"
)

func TestHysteria2SubscriptionErrorsAreClear(t *testing.T) {
	for _, test := range []struct {
		name    string
		write   func(http.ResponseWriter, error)
		err     error
		status  int
		message string
	}{
		{"subscription", writeSubscriptionPublishedNodeError, subscriptionstore.ErrHysteriaPlanUnsupported, http.StatusBadRequest, "仅 Xray 内核的 Hysteria2"},
		{"migration", writeProxyError, proxystore.ErrHysteriaSubscriptionMigration, http.StatusConflict, "请先移除相关发布节点后再切换回 Sing-box"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			test.write(response, test.err)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.message) {
				t.Fatalf("response = %d %s", response.Code, response.Body.String())
			}
		})
	}
}
