package flowlang

import (
	"context"
	"strings"
	"testing"
)

func TestChartBuiltinsRangeDateRangePercentileEntriesIndexBy(t *testing.T) {
	env := StaticEnv{
		"nums":    ListType(IntType()),
		"optNums": ListType(IntType().AsNullable()),
		"qSales":  NewObjectType("QSales", map[string]FieldSpec{"q1": {Type: IntType()}, "q2": {Type: IntType()}}),
		"rows": ListType(NewObjectType("Row", map[string]FieldSpec{
			"id":     {Type: StringType()},
			"amount": {Type: IntType()},
		})),
	}
	vars := map[string]any{
		"nums":    []any{10, 40, 20, 30},
		"optNums": []any{10, nil, 30},
		"qSales":  map[string]any{"q2": 200, "q1": 100},
		"rows": []any{
			map[string]any{"id": "o1", "amount": 50},
			map[string]any{"id": "o2", "amount": 180},
		},
	}

	// range
	if got := evalTestExpr(t, `size(range(0, 5))`, env, vars, IntType()); got.Int != 5 {
		t.Fatalf("range(0,5) len = %+v", got)
	}
	if got := evalTestExpr(t, `sum(range(0, 10, 3))`, env, vars, IntType()); got.Int != 18 { // 0+3+6+9
		t.Fatalf("range(0,10,3) sum = %+v, want 18", got)
	}
	if got := evalTestExpr(t, `first(range(5, 0, -2)) ?? -1`, env, vars, IntType()); got.Int != 5 {
		t.Fatalf("range(5,0,-2) first = %+v", got)
	}

	// date_range
	if got := evalTestExpr(t, `join(date_range("2026-12-01", "2026-12-03", "day"), ",")`, env, vars, StringType()); got.Str != "2026-12-01,2026-12-02,2026-12-03" {
		t.Fatalf("date_range day = %q", got.Str)
	}
	if got := evalTestExpr(t, `join(date_range("2026-11-01", "2027-01-15", "month"), ",")`, env, vars, StringType()); got.Str != "2026-11,2026-12,2027-01" {
		t.Fatalf("date_range month = %q", got.Str)
	}
	if got := evalTestExpr(t, `size(date_range("2026-12-05", "2026-12-01", "day"))`, env, vars, IntType()); got.Int != 0 {
		t.Fatalf("reversed date_range should be empty, got %+v", got)
	}

	// percentile
	if got := evalTestExpr(t, `round(percentile(nums, 50) ?? 0, 2)`, env, vars, DecimalType()); got.Dec.String() != "25.00" {
		t.Fatalf("p50([10,20,30,40]) = %s, want 25.00", got.Dec.String())
	}
	if got := evalTestExpr(t, `round(percentile(nums, 95) ?? 0, 2)`, env, vars, DecimalType()); got.Dec.String() != "38.50" {
		t.Fatalf("p95([10,20,30,40]) = %s, want 38.50", got.Dec.String())
	}
	if got := evalTestExpr(t, `percentile([], 95)`, env, vars, nil); !got.IsNull() {
		t.Fatalf("percentile([], 95) = %+v, want null", got)
	}
	if _, diags := CompileExpr("bad.expr", `percentile(optNums, 95)`, env, nil, ExprCheckOptions{}); !HasErrors(diags) {
		t.Fatal("expected percentile(list<int?>) to fail static type check without compact()")
	}

	// entries & from_entries (sorted deterministic order + typed homogeneous values)
	if got := evalTestExpr(t, `join(entries(qSales).map(e, e.key + ":" + string(e.value)), ",")`, env, vars, StringType()); got.Str != "q1:100,q2:200" {
		t.Fatalf("entries(qSales) = %q, want q1:100,q2:200", got.Str)
	}
	if got := evalTestExpr(t, `get(from_entries(entries(qSales)), "q2", 0)`, env, vars, nil); got.Int != 200 {
		t.Fatalf("from_entries round-trip = %+v, want 200", got)
	}

	// index_by O(1) lookup
	if got := evalTestExpr(t, `get(index_by(rows, "id"), "o2", null)?.amount ?? 0`, env, vars, IntType()); got.Int != 180 {
		t.Fatalf("index_by lookup = %+v, want 180", got)
	}

	// Bounds enforcement at runtime
	rt, _ := NewRuntime(RuntimeConfig{})
	for _, bad := range []string{`range(0, 2000)`, `range(0, 5, 0)`, `date_range("2020-01-01", "2026-01-01", "day")`, `percentile(nums, 101)`} {
		ce, diags := CompileExpr("bound.expr", bad, env, nil, ExprCheckOptions{})
		if HasErrors(diags) {
			t.Fatalf("unexpected compile error for %q: %v", bad, diags)
		}
		if _, err := rt.EvalExpr(context.Background(), ce, vars); err == nil {
			t.Fatalf("expected runtime bound error for %q", bad)
		}
	}
}

const chartTestAPI = `
connector bi { protocol: http }

type SalesRow {
  id: string
  created_at: string
  channel: string
  amount_fen: int
  latency_ms: int
  cost_fen: int @confidential
}

endpoint bi.sales.list {
  connector: bi
  effect: read
  method: GET
  path: "/sales"
  input {}
  output: list<SalesRow>
}
`

func compileChartFlow(t *testing.T, src string) *CompiledFlow {
	t.Helper()
	loader := MapSourceLoader{Files: map[string]string{"bi.api": chartTestAPI}}
	cf, diags := CompileFlow("chart.flow", src, CheckOptions{SourceLoader: loader})
	if HasErrors(diags) || cf == nil {
		t.Fatalf("CompileFlow failed: %v", diags)
	}
	return cf
}

func TestChartZeroFilledTimeSeriesWithWindowAndIRRoundTrip(t *testing.T) {
	flowSrc := `
import bi from "./bi.api"

/// 近4天时间轴补零 + 累计GMV + 3日移动均线 + 日环比 + 延迟P95
flow daily_sales_chart {
  inputs {
    start_day: string
    end_day: string
  }

  fetch orders = bi.sales.list { with {} }

  let days = date_range(input.start_day, input.end_day, "day").map(d, { day: d })

  view daily_raw = orders {
    derive { day: date_format(created_at, "YYYY-MM-DD") }
    group_by day {
      sales: sum(group.map(o, o.amount_fen))
    }
  }

  view chart_series = days {
    attach daily_raw on day == day as hit
    derive { sales: hit?.sales ?? 0 }
    window {
      rank: row_index + 1
      cum_sales: running_sum(sales)
      avg_so_far: round(running_avg(sales), 2)
      ma3: round(moving_avg(sales, 3), 2)
      diff_prev: prev != null ? sales - prev.sales : 0
    }
    select {
      day: day
      rank: rank
      sales: sales
      cum_sales: cum_sales
      avg_so_far: avg_so_far
      ma3: ma3
      diff_prev: diff_prev
    }
  }

  output {
    series: chart_series
    p95_latency: round(percentile(orders.map(o, o.latency_ms), 95) ?? 0, 2)
  }
}
`
	cf := compileChartFlow(t, flowSrc)
	irJSON, err := cf.MarshalJCS()
	if err != nil {
		t.Fatalf("MarshalJCS failed: %v", err)
	}
	reloaded, err := LoadCompiledIR(irJSON, cf.catalog, &cf.policy)
	if err != nil {
		t.Fatalf("LoadCompiledIR failed: %v", err)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"bi.sales.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				// Dec 02 has NO orders -> must be zero-filled!
				return &TransportResponse{Data: ListValue([]Value{
					MapValue(map[string]Value{"id": StringValue("1"), "created_at": StringValue("2026-12-01T10:00:00Z"), "channel": StringValue("app"), "amount_fen": IntValue(100), "latency_ms": IntValue(10), "cost_fen": IntValue(50)}),
					MapValue(map[string]Value{"id": StringValue("2"), "created_at": StringValue("2026-12-03T12:00:00Z"), "channel": StringValue("web"), "amount_fen": IntValue(200), "latency_ms": IntValue(20), "cost_fen": IntValue(80)}),
					MapValue(map[string]Value{"id": StringValue("3"), "created_at": StringValue("2026-12-04T15:00:00Z"), "channel": StringValue("app"), "amount_fen": IntValue(300), "latency_ms": IntValue(40), "cost_fen": IntValue(120)}),
				})}, nil
			},
		},
	}

	for _, tc := range []struct {
		name string
		flow *CompiledFlow
	}{{"direct", cf}, {"ir_reloaded", reloaded}} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
			res, err := rt.Run(context.Background(), tc.flow, RunRequest{
				Inputs: map[string]any{"start_day": "2026-12-01", "end_day": "2026-12-04"},
			})
			if err != nil || res.Status != StatusOK {
				t.Fatalf("run failed: res=%+v err=%v", res, err)
			}
			series := res.Output.Map["series"].List
			if len(series) != 4 {
				t.Fatalf("expected 4 days, got %d", len(series))
			}
			// Day 1: sales=100, cum=100, ma3=100.00, diff=0, rank=1
			// Day 2: sales=0 (zero-filled!), cum=100, ma3=50.00, diff=-100, rank=2
			// Day 3: sales=200, cum=300, ma3=100.00, diff=200, rank=3
			// Day 4: sales=300, cum=600, ma3=166.67, diff=100, rank=4
			if series[1].Map["day"].Str != "2026-12-02" || series[1].Map["sales"].Int != 0 || series[1].Map["diff_prev"].Int != -100 {
				t.Fatalf("unexpected zero-filled day 2: %+v", series[1].Map)
			}
			if series[3].Map["rank"].Int != 4 || series[3].Map["cum_sales"].Int != 600 || series[3].Map["ma3"].Dec.String() != "166.67" || series[3].Map["avg_so_far"].Dec.String() != "150.00" {
				t.Fatalf("unexpected day 4 window metrics: %+v", series[3].Map)
			}
			if res.Output.Map["p95_latency"].Dec.String() != "38.00" {
				t.Fatalf("expected p95_latency=38.00, got %s", res.Output.Map["p95_latency"].Dec.String())
			}
		})
	}
}

func TestMultiKeyGroupByAndMatrixReshapeWithIRRoundTrip(t *testing.T) {
	flowSrc := `
import bi from "./bi.api"

/// 多键 group_by (日期 x 渠道) + index_by 构造多系列矩阵
flow multi_series_chart {
  fetch orders = bi.sales.list { with {} }

  view by_day_channel = orders {
    derive { day: date_format(created_at, "YYYY-MM-DD") }
    group_by day, channel {
      bucket_id: day + "|" + channel
      sales: sum(group.map(o, o.amount_fen))
      cnt: size(group)
    }
    sort day asc, channel asc
  }

  let days = unique(by_day_channel.map(r, r.day))
  let channels = unique(by_day_channel.map(r, r.channel))
  let lookup = index_by(by_day_channel, "bucket_id")

  output {
    xAxis: days
    rows: by_day_channel
    series: channels.map(ch, {
      name: ch,
      data: days.map(d, get(lookup, d + "|" + ch, null)?.sales ?? 0)
    })
  }
}
`
	cf := compileChartFlow(t, flowSrc)
	irJSON, err := cf.MarshalJCS()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadCompiledIR(irJSON, cf.catalog, &cf.policy)
	if err != nil {
		t.Fatal(err)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"bi.sales.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{Data: ListValue([]Value{
					MapValue(map[string]Value{"id": StringValue("1"), "created_at": StringValue("2026-12-01T08:00:00Z"), "channel": StringValue("app"), "amount_fen": IntValue(100), "latency_ms": IntValue(10), "cost_fen": IntValue(50)}),
					MapValue(map[string]Value{"id": StringValue("2"), "created_at": StringValue("2026-12-01T09:00:00Z"), "channel": StringValue("app"), "amount_fen": IntValue(50), "latency_ms": IntValue(12), "cost_fen": IntValue(20)}),
					MapValue(map[string]Value{"id": StringValue("3"), "created_at": StringValue("2026-12-01T10:00:00Z"), "channel": StringValue("web"), "amount_fen": IntValue(200), "latency_ms": IntValue(15), "cost_fen": IntValue(90)}),
					MapValue(map[string]Value{"id": StringValue("4"), "created_at": StringValue("2026-12-02T11:00:00Z"), "channel": StringValue("app"), "amount_fen": IntValue(300), "latency_ms": IntValue(20), "cost_fen": IntValue(100)}),
				})}, nil
			},
		},
	}

	for _, flow := range []*CompiledFlow{cf, reloaded} {
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
		res, err := rt.Run(context.Background(), flow, RunRequest{})
		if err != nil || res.Status != StatusOK {
			t.Fatalf("multi_series run failed: res=%+v err=%v", res, err)
		}
		rows := res.Output.Map["rows"].List
		if len(rows) != 3 {
			t.Fatalf("expected 3 composite (day,channel) rows, got %d", len(rows))
		}
		if rows[0].Map["day"].Str != "2026-12-01" || rows[0].Map["channel"].Str != "app" || rows[0].Map["sales"].Int != 150 || rows[0].Map["cnt"].Int != 2 {
			t.Fatalf("unexpected first group_by row: %+v", rows[0].Map)
		}
		series := res.Output.Map["series"].List
		if len(series) != 2 {
			t.Fatalf("expected 2 channel series, got %d", len(series))
		}
		// app: [150, 300], web: [200, 0]
		if series[0].Map["name"].Str != "app" || series[0].Map["data"].List[0].Int != 150 || series[0].Map["data"].List[1].Int != 300 {
			t.Fatalf("unexpected app series: %+v", series[0].Map)
		}
		if series[1].Map["name"].Str != "web" || series[1].Map["data"].List[0].Int != 200 || series[1].Map["data"].List[1].Int != 0 {
			t.Fatalf("unexpected web series: %+v", series[1].Map)
		}
	}
}

func TestChartStaticSafetyWindowAndTaint(t *testing.T) {
	loader := MapSourceLoader{Files: map[string]string{"bi.api": chartTestAPI}}

	cases := []struct {
		name     string
		src      string
		wantCode string
	}{
		{
			name: "running_sum outside window rejected",
			src: `
import bi from "./bi.api"
/// 非法在 derive 里调用 running_sum
flow bad_win_outside {
  fetch orders = bi.sales.list { with {} }
  output orders {
    derive { c: running_sum(amount_fen) }
    omit [cost_fen]
  }
}
`,
			wantCode: CodeSyntaxUnexpected,
		},
		{
			name: "prev dereference without null check rejected",
			src: `
import bi from "./bi.api"
/// prev 未判空解引用
flow bad_prev_deref {
  fetch orders = bi.sales.list { with {} }
  output orders {
    window { diff: amount_fen - prev.amount_fen }
    omit [cost_fen]
  }
}
`,
			wantCode: CodeNullableDeref,
		},
		{
			name: "confidential taint propagates through running_sum",
			src: `
import bi from "./bi.api"
/// running_sum 传播 @confidential 污点
flow bad_win_taint {
  fetch orders = bi.sales.list { with {} }
  output orders {
    window { cum_cost: running_sum(cost_fen) }
    select { id: id, cum_cost: cum_cost }
  }
}
`,
			wantCode: CodeSecTaintExposed,
		},
		{
			name: "confidential taint propagates through entries()",
			src: `
import bi from "./bi.api"
/// entries 传播 @confidential 污点
flow bad_entries_taint {
  fetch orders = bi.sales.list { with {} }
  output {
    kv: orders.map(o, entries(o))
  }
}
`,
			wantCode: CodeSecTaintExposed,
		},
		{
			name: "moving_avg invalid window size rejected",
			src: `
import bi from "./bi.api"
/// moving_avg 窗口宽度超限
flow bad_ma_size {
  fetch orders = bi.sales.list { with {} }
  output orders {
    window { ma: moving_avg(amount_fen, 500) }
    omit [cost_fen]
  }
}
`,
			wantCode: CodeBudgetUnbounded,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags := CompileFlow("bad.flow", tc.src, CheckOptions{SourceLoader: loader})
			found := false
			for _, d := range diags {
				if d.Code == tc.wantCode {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected %s, got: %v (contains=%v)", tc.wantCode, diags, strings.Contains(diags[0].Message, ""))
			}
		})
	}
}
