package tmind

import (
	"math"
	"testing"
)

func TestAccumulateUsageAcrossToolRounds(t *testing.T) {
	var dst map[string]interface{}
	accumulateUsage(&dst, map[string]interface{}{"prompt_tokens": float64(240), "completion_tokens": float64(90), "total_tokens": float64(330)})
	accumulateUsage(&dst, map[string]interface{}{"prompt_tokens": float64(300), "completion_tokens": float64(160), "total_tokens": float64(460)})
	in, out := orgUsageNumbers(dst)
	if in != 540 || out != 250 {
		t.Fatalf("want 540/250 got %d/%d (%v)", in, out, dst)
	}
	// 没有 usage 的轮次不应清掉此前累计值。
	accumulateUsage(&dst, nil)
	in2, out2 := orgUsageNumbers(dst)
	if in2 != 540 || out2 != 250 {
		t.Fatalf("nil usage should keep totals, got %d/%d", in2, out2)
	}
}

func TestOrgCostSmallAmountsAreNotRoundedToZero(t *testing.T) {
	p := ModelProvider{PriceInPerM: 0.5, PriceOutPerM: 1.5}
	in, out := 700, 298
	cost := orgCostUSD(p, in, out)
	if cost <= 0 || math.Abs(cost-0.000797) > 1e-9 {
		t.Fatalf("unexpected cost %v", cost)
	}
	if r := round6(cost); r <= 0 || r != 0.000797 {
		t.Fatalf("round6 lost precision: %v", r)
	}
	if z := orgCostUSD(ModelProvider{}, in, out); z != 0 {
		t.Fatalf("unconfigured price must be 0, got %v", z)
	}
}

func TestModelSavePriceFieldsAndVPTD(t *testing.T) {
	srv, ts := newTestServer(t)
	code, out := do(t, ts, "POST", "/api/models", tok, `{"name":" priced ","kind":"openai","baseUrl":"http://127.0.0.1:1/v1","model":"mock","apiKey":"sk-test-1234","priceInPerM":0.5,"priceOutPerM":1.5}`, nil)
	mustOK(t, code, out, "save priced model")
	modelObj := out["model"].(map[string]interface{})
	if modelObj["priceInPerM"] != 0.5 || modelObj["priceOutPerM"] != 1.5 {
		t.Fatalf("price fields not returned: %v", modelObj)
	}
	if modelObj["keySealed"] != nil {
		t.Fatalf("sealed key must not leak: %v", modelObj)
	}
	modelID := modelObj["id"].(string)
	p, ok := srv.Platform.getModel(modelID)
	if !ok || p.PriceInPerM != 0.5 || p.PriceOutPerM != 1.5 {
		t.Fatalf("price fields not persisted in platform state: %+v", p)
	}
	code, _ = do(t, ts, "POST", "/api/models", tok, `{"name":"bad","kind":"openai","baseUrl":"http://127.0.0.1:1/v1","model":"mock","priceInPerM":-1}`, nil)
	if code != 400 {
		t.Fatalf("negative price should 400, got %d", code)
	}
}
