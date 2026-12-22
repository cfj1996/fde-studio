import { randomUUID } from "node:crypto";
import { z } from "zod";

export const ObservabilityEventTypeSchema = z.enum([
  "discovery_hit",
  "unauthorized_block",
  "change_staged",
  "change_applied",
  "change_uncertain",
  "manual_review",
]);
export type ObservabilityEventType = z.infer<typeof ObservabilityEventTypeSchema>;

export const ObservabilityEventSchema = z.object({
  event_type: ObservabilityEventTypeSchema,
  module_id: z.string().min(1),
  system_id: z.string().min(1),
  site_id: z.string().min(1).optional(),
  actor_id: z.string().min(1).optional(),
  timestamp: z.string().min(1).optional(),
});
export type ObservabilityEvent = z.infer<typeof ObservabilityEventSchema>;

export const GapTicketStatusSchema = z.enum(["open", "triaged", "closed"]);
export type GapTicketStatus = z.infer<typeof GapTicketStatusSchema>;

export const GapTicketSchema = z.object({
  gap_id: z.string().min(1),
  user_utterance: z.string().min(1),
  system_id: z.string().min(1).optional(),
  actor_id: z.string().min(1),
  status: GapTicketStatusSchema,
  created_at: z.string().min(1),
  notes: z.string().min(1).optional(),
});
export type GapTicket = z.infer<typeof GapTicketSchema>;

export const ReportGapInputSchema = z.object({
  user_utterance: z.string().min(1),
  system_id: z.string().min(1).optional(),
  actor_id: z.string().min(1),
  notes: z.string().min(1).optional(),
});
export type ReportGapInput = z.infer<typeof ReportGapInputSchema>;

export interface EventCounts {
  discovery_hit: number;
  unauthorized_block: number;
  change_staged: number;
  change_applied: number;
  change_uncertain: number;
  manual_review: number;
}

export interface ModuleObservabilitySummary {
  module_id: string;
  system_id: string;
  total_events: number;
  totals: EventCounts;
  approval_rate: number;
  unauthorized_block_rate: number;
  uncertain_rate: number;
}

export interface ObservabilitySummary {
  total_events: number;
  totals: EventCounts;
  approval_rate: number;
  unauthorized_block_rate: number;
  uncertain_rate: number;
  by_module: Record<string, ModuleObservabilitySummary>;
  open_gaps_count: number;
}

export interface GapFilter {
  status?: GapTicketStatus;
  system_id?: string;
}

function emptyCounts(): EventCounts {
  return {
    discovery_hit: 0,
    unauthorized_block: 0,
    change_staged: 0,
    change_applied: 0,
    change_uncertain: 0,
    manual_review: 0,
  };
}

function computeRates(counts: EventCounts): {
  approval_rate: number;
  unauthorized_block_rate: number;
  uncertain_rate: number;
} {
  const approvalRate =
    counts.change_staged > 0 ? counts.change_applied / counts.change_staged : 0;

  const accessTotal = counts.discovery_hit + counts.unauthorized_block;
  const unauthorizedBlockRate =
    accessTotal > 0 ? counts.unauthorized_block / accessTotal : 0;

  const uncertainDenom =
    counts.change_staged > 0
      ? counts.change_staged
      : counts.change_applied + counts.change_uncertain;
  const uncertainRate =
    uncertainDenom > 0 ? counts.change_uncertain / uncertainDenom : 0;

  return {
    approval_rate: approvalRate,
    unauthorized_block_rate: unauthorizedBlockRate,
    uncertain_rate: uncertainRate,
  };
}

export class ObservabilityStore {
  private readonly events: ObservabilityEvent[] = [];
  private readonly gaps: GapTicket[] = [];

  recordEvent(input: ObservabilityEvent): ObservabilityEvent {
    const parsed = ObservabilityEventSchema.parse(input);
    const stored: ObservabilityEvent = {
      ...parsed,
      timestamp: parsed.timestamp ?? new Date().toISOString(),
    };
    this.events.push(stored);
    return stored;
  }

  listEvents(): ObservabilityEvent[] {
    return [...this.events];
  }

  getSummary(): ObservabilitySummary {
    const totals = emptyCounts();
    const moduleBuckets = new Map<
      string,
      { system_id: string; total_events: number; totals: EventCounts }
    >();

    for (const event of this.events) {
      totals[event.event_type] += 1;

      let bucket = moduleBuckets.get(event.module_id);
      if (!bucket) {
        bucket = {
          system_id: event.system_id,
          total_events: 0,
          totals: emptyCounts(),
        };
        moduleBuckets.set(event.module_id, bucket);
      }
      bucket.total_events += 1;
      bucket.totals[event.event_type] += 1;
    }

    const byModule: Record<string, ModuleObservabilitySummary> = {};
    for (const [moduleId, bucket] of moduleBuckets) {
      const rates = computeRates(bucket.totals);
      byModule[moduleId] = {
        module_id: moduleId,
        system_id: bucket.system_id,
        total_events: bucket.total_events,
        totals: bucket.totals,
        ...rates,
      };
    }

    const overallRates = computeRates(totals);

    return {
      total_events: this.events.length,
      totals,
      ...overallRates,
      by_module: byModule,
      open_gaps_count: this.gaps.filter((g) => g.status === "open").length,
    };
  }

  reportGap(input: ReportGapInput): GapTicket {
    const parsed = ReportGapInputSchema.parse(input);
    const ticket: GapTicket = {
      gap_id: `gap_${randomUUID().slice(0, 12)}`,
      user_utterance: parsed.user_utterance,
      ...(parsed.system_id !== undefined ? { system_id: parsed.system_id } : {}),
      actor_id: parsed.actor_id,
      status: "open",
      created_at: new Date().toISOString(),
      ...(parsed.notes !== undefined ? { notes: parsed.notes } : {}),
    };
    this.gaps.push(ticket);
    return ticket;
  }

  listGaps(filter?: GapFilter): GapTicket[] {
    let results = [...this.gaps];
    if (filter?.status) {
      results = results.filter((g) => g.status === filter.status);
    }
    if (filter?.system_id) {
      results = results.filter((g) => g.system_id === filter.system_id);
    }
    return results;
  }
}
