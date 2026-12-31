import { useMemo, useState } from 'react';
import type { TimelineCategory, TimelineEvent } from '../../types/domain';
import { formatDateTime } from '../../utils/format';

const CATEGORY_LABEL: Record<TimelineCategory, string> = {
  CASE_EVENT: 'Case',
  AGENT_EVENT: 'KITO Agent',
  PROPOSAL_EVENT: 'Proposal',
  APPROVAL_EVENT: 'Approval',
  ACTION_EVENT: 'Fulfilment',
};

const AUDIT_TITLE_MAP: Record<string, string> = {
  'CASE_CREATED on Case': 'Case opened',
  'EVIDENCE_UPLOADED on CaseEvidence': 'Evidence uploaded',
  'CASE_REOPENED_AFTER_EVIDENCE on Case': 'Case reopened after evidence upload',
  'AGENT_RUN_STARTED on AgentRun': 'KITO investigation started',
  'PROPOSAL_APPROVED on ResolutionProposal': 'Proposal approved by Supervisor',
  'PROPOSAL_REJECTED on ResolutionProposal': 'Proposal rejected by Supervisor',
  'ACTION_COMPLETED on ResolutionAction': 'Resolution fulfilment completed',
  'CASE_CLOSED on Case': 'Case closed',
};

function formatTimelineTitle(raw: string): string {
  if (AUDIT_TITLE_MAP[raw]) return AUDIT_TITLE_MAP[raw];
  const match = /^([A-Z0-9_]+)\s+on\s+[A-Za-z]+$/.exec(raw.trim());
  if (!match) return raw;
  const words = match[1].toLowerCase().split('_');
  return words.map((w, i) => (i === 0 ? w.charAt(0).toUpperCase() + w.slice(1) : w)).join(' ');
}

export function ActivityTimeline({ events }: { events: TimelineEvent[] }) {
  const [filter, setFilter] = useState<'ALL' | 'AGENT' | 'DECISION'>('ALL');

  const sortedEvents = useMemo(() => {
    const ordered = [...events].sort(
      (a, b) => new Date(a.occurredAt).getTime() - new Date(b.occurredAt).getTime()
    );
    if (filter === 'AGENT') {
      return ordered.filter((e) => e.category === 'AGENT_EVENT');
    }
    if (filter === 'DECISION') {
      return ordered.filter(
        (e) =>
          e.category === 'PROPOSAL_EVENT' ||
          e.category === 'APPROVAL_EVENT' ||
          e.category === 'ACTION_EVENT'
      );
    }
    return ordered;
  }, [events, filter]);

  return (
    <section
      id="riwayat"
      aria-labelledby="heading-timeline"
      className="work-card scroll-mt-28 overflow-hidden"
    >
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border bg-[#f7ecd9] px-5 py-4">
        <div>
          <h2 id="heading-timeline" className="text-lg font-bold tracking-tight">
            Case history
          </h2>
          <p className="mt-0.5 text-xs text-ink-muted">
            {events.length} {events.length === 1 ? 'activity' : 'activities'} · Oldest to newest
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-1" role="group" aria-label="Filter case history">
          {(
            [
              { id: 'ALL', label: 'All' },
              { id: 'AGENT', label: 'KITO' },
              { id: 'DECISION', label: 'Decisions' },
            ] as const
          ).map((tab) => (
            <button
              key={tab.id}
              type="button"
              aria-pressed={filter === tab.id}
              onClick={() => setFilter(tab.id)}
              className={`work-touch min-h-[36px] rounded-sm border px-2.5 text-xs font-semibold ${
                filter === tab.id
                  ? 'border-transparent bg-[#2e1a0f] text-[#f7ead2]'
                  : 'border-border bg-surface-muted text-ink-muted hover:text-ink'
              }`}
            >
              {tab.label}
            </button>
          ))}
        </div>
      </div>

      {sortedEvents.length === 0 ? (
        <p className="p-4 text-xs text-ink-muted">
          {events.length ? 'No activity in this category. Choose All to see the full history.' : 'Activity will appear here as the case is updated.'}
        </p>
      ) : (
        <ol className="work-timeline my-2 mr-4 !ml-5">
          {sortedEvents.map((evt) => (
            <li
              key={evt.id}
              className="work-timeline-item work-status text-xs"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-ink-muted">{CATEGORY_LABEL[evt.category]}</span>
                <time
                  dateTime={evt.occurredAt}
                  className="text-[11px] tabular-nums text-ink-muted"
                >
                  {formatDateTime(evt.occurredAt)}
                </time>
              </div>
              <div className="mt-1 text-sm font-semibold text-ink">{formatTimelineTitle(evt.title)}</div>
              {evt.detail && (
                <p className="mt-1 leading-relaxed text-ink-muted">{evt.detail}</p>
              )}
              <div className="mt-1.5 text-[11px] text-ink-muted">
                Actor: <span className="font-medium text-ink">{evt.actorLabel}</span>
              </div>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
