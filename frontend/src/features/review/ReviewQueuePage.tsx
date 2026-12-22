import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, ClipboardCheck, ExternalLink, HelpCircle, XCircle } from 'lucide-react';
import { reviewApi, type ReviewQueueItem } from '@/api/review';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { AffectedFormsGraph } from './AffectedFormsGraph';

export function ReviewQueuePage() {
  const { session, financialYear } = useAuth();
  const queryClient = useQueryClient();
  const [searchParams] = useSearchParams();
  const companyFilter = searchParams.get('company_id') ?? '';

  const [typeFilter, setTypeFilter] = useState<string>('');
  const [showQueries, setShowQueries] = useState(false);
  const [replyDrafts, setReplyDrafts] = useState<Record<string, string>>({});
  const [selectedFindingId, setSelectedFindingId] = useState<string | null>(null);
  const [selectedItemId, setSelectedItemId] = useState<string | null>(null);
  const [reasonText, setReasonText] = useState('');
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const queueQ = useQuery({
    queryKey: ['review-queue', financialYear, companyFilter, typeFilter],
    queryFn: () =>
      reviewApi.listQueue(financialYear, {
        companyId: companyFilter || undefined,
        itemType: typeFilter || undefined,
      }),
  });

  const queriesQ = useQuery({
    queryKey: ['client-queries', companyFilter],
    queryFn: () => reviewApi.listClientQueries(companyFilter || undefined, 'all'),
  });

  const findingQ = useQuery({
    queryKey: ['finding-detail', selectedFindingId],
    queryFn: () => reviewApi.getFindingDetail(selectedFindingId!),
    enabled: Boolean(selectedFindingId),
  });

  const items = queueQ.data?.items ?? [];
  const clientQueries = queriesQ.data?.queries ?? [];
  const canApprove = Boolean(session?.permissions.can_approve_form);
  const canReview = Boolean(session?.permissions.can_review_and_query);

  const handleQueryReply = async (queryId: string, close: boolean) => {
    setErrorMsg(null);
    try {
      await reviewApi.respondClientQuery(queryId, replyDrafts[queryId] ?? '', close);
      setFeedback(close ? 'Client query closed.' : 'Client response recorded and linked review item re-opened.');
      setReplyDrafts((prev) => ({ ...prev, [queryId]: '' }));
      await queryClient.invalidateQueries({ queryKey: ['client-queries'] });
      await queryClient.invalidateQueries({ queryKey: ['review-queue'] });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Failed to update client query');
    }
  };

  const runAction = async (
    itemId: string,
    action: 'approve' | 'reject' | 'ask_client' | 'accept_difference',
    reason?: string,
  ) => {
    setErrorMsg(null);
    setFeedback(null);
    try {
      const res = await reviewApi.executeAction(itemId, { action, reason });
      setFeedback(`Action "${action}" applied — updated client risk score: ${res.updated_risk_score}.`);
      setReasonText('');
      if (res.new_item_status === 'resolved') {
        setSelectedFindingId(null);
        setSelectedItemId(null);
      }
      await queryClient.invalidateQueries({ queryKey: ['review-queue'] });
      await queryClient.invalidateQueries({ queryKey: ['review-overview'] });
      await queryClient.invalidateQueries({ queryKey: ['client-queries'] });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Action failed');
    }
  };

  const openItem = (it: ReviewQueueItem) => {
    setSelectedItemId(it.id);
    if (it.item_type === 'reconciliation_finding') {
      setSelectedFindingId(it.reference_id);
    } else {
      setSelectedFindingId(null);
    }
  };

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">CA Review Task Queue</h1>
          <p className="text-sm text-slate-500 mt-1">
            Spec 3 — Live inbox of prepared forms, risk flags, Tally push previews, new-form alerts, and client queries (FY {financialYear}).
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {[
            { id: '', label: 'All Open' },
            { id: 'reconciliation_finding', label: 'Risk Flags' },
            { id: 'prepared_form', label: 'Prepared Forms' },
            { id: 'tally_push_preview', label: 'Tally Pushes' },
            { id: 'new_form_alert', label: 'New Form Alerts' },
          ].map((f) => (
            <Button
              key={f.id}
              size="sm"
              variant={!showQueries && typeFilter === f.id ? 'default' : 'outline'}
              onClick={() => {
                setShowQueries(false);
                setTypeFilter(f.id);
              }}
            >
              {f.label}
            </Button>
          ))}
          <Button size="sm" variant={showQueries ? 'default' : 'outline'} onClick={() => setShowQueries(true)}>
            Client Queries ({clientQueries.filter((q) => q.status === 'open').length})
          </Button>
        </div>
      </div>

      {feedback && <div className="rounded-md border border-emerald-200 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-800">{feedback}</div>}
      {errorMsg && <div className="rounded-md border border-red-200 bg-red-50 px-4 py-2.5 text-sm text-red-700">{errorMsg}</div>}

      {showQueries ? (
        <Card>
          <CardHeader>
            <CardTitle>Client Queries Tracker ({clientQueries.length})</CardTitle>
            <CardDescription>Track questions raised via Ask Client, record client replies, and automatically re-open linked review items.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {clientQueries.length === 0 ? (
              <p className="text-sm text-slate-500 py-6 text-center">No client queries logged yet.</p>
            ) : (
              clientQueries.map((q) => (
                <div key={q.id} className="rounded-lg border border-slate-200 p-4 space-y-2 text-sm">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold text-slate-900">{q.company_name}</span>
                    <Badge variant={q.status === 'open' ? 'medium' : 'low'} className="uppercase text-[10px]">
                      {q.status}
                    </Badge>
                  </div>
                  <p className="text-slate-800">{q.question_text}</p>
                  <div className="text-xs text-slate-500">
                    Asked by {q.asked_by_name} on {String(q.asked_at).slice(0, 10)}
                  </div>
                  {q.client_response && (
                    <div className="rounded bg-emerald-50 border border-emerald-200 px-3 py-2 text-xs text-emerald-900">
                      <strong>Client Response:</strong> {q.client_response}
                    </div>
                  )}
                  {canReview && q.status !== 'closed' && (
                    <div className="flex flex-wrap gap-2 pt-1">
                      <Input
                        className="flex-1 min-w-[220px]"
                        placeholder="Record client explanation / supporting confirmation..."
                        value={replyDrafts[q.id] ?? ''}
                        onChange={(e) => setReplyDrafts((prev) => ({ ...prev, [q.id]: e.target.value }))}
                      />
                      <Button size="sm" onClick={() => void handleQueryReply(q.id, false)}>
                        Save Reply &amp; Re-Open Item
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => void handleQueryReply(q.id, true)}>
                        Close Query
                      </Button>
                    </div>
                  )}
                </div>
              ))
            )}
          </CardContent>
        </Card>
      ) : (
      <div className="grid grid-cols-1 lg:grid-cols-5 gap-5">
        {/* Queue list */}
        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ClipboardCheck className="h-4 w-4 text-indigo-600" />
              Pending Items ({items.length})
            </CardTitle>
            <CardDescription>Auto-refreshes via live Server-Sent Events.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2.5">
            {items.length === 0 && (
              <div className="rounded-lg border border-dashed border-emerald-300 bg-emerald-50/50 p-6 text-center text-sm text-emerald-800">
                <CheckCircle2 className="h-5 w-5 mx-auto mb-1.5" />
                Review queue is clear!
              </div>
            )}
            {items.map((it) => (
              <div
                key={it.id}
                onClick={() => openItem(it)}
                className={`rounded-lg border p-3 text-sm cursor-pointer transition-colors space-y-1.5 ${
                  selectedItemId === it.id ? 'border-indigo-500 bg-indigo-50/40' : 'border-slate-200 hover:bg-slate-50'
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <Badge variant={it.severity} className="uppercase text-[10px]">
                    {it.severity}
                  </Badge>
                  <Badge variant="outline" className="text-[10px]">
                    {it.item_type.replaceAll('_', ' ')}
                  </Badge>
                </div>
                <div className="font-medium text-slate-900 leading-snug">{it.title}</div>
                <div className="flex items-center justify-between text-xs text-slate-500">
                  <span>{it.company_name}</span>
                  {it.status === 'client_queried' && <Badge variant="medium">Client Queried</Badge>}
                </div>
                <div className="flex items-center gap-2 pt-1">
                  {it.item_type === 'prepared_form' && (
                    <Link to={`/forms/${it.reference_id}?review_item_id=${it.id}`} onClick={(e) => e.stopPropagation()}>
                      <Button size="sm" variant="outline" className="h-7 text-xs">
                        <ExternalLink className="h-3 w-3" />
                        Inspect Form View
                      </Button>
                    </Link>
                  )}
                  {it.item_type !== 'reconciliation_finding' && canApprove && (
                    <Button
                      size="sm"
                      className="h-7 text-xs"
                      onClick={(e) => {
                        e.stopPropagation();
                        void runAction(it.id, 'approve');
                      }}
                    >
                      Approve
                    </Button>
                  )}
                </div>
              </div>
            ))}
          </CardContent>
        </Card>

        {/* Risk Flag Detail Window + React Flow Affected-Forms Chain */}
        <Card className="lg:col-span-3">
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <AlertTriangle className="h-4 w-4 text-amber-600" />
              Risk Flag Forensic Window &amp; Affected Forms Chain
            </CardTitle>
            <CardDescription>Select a risk flag on the left to inspect source vouchers, difference breakdown, and downstream impact.</CardDescription>
          </CardHeader>
          <CardContent>
            {!selectedFindingId && (
              <p className="text-sm text-slate-500 py-10 text-center">
                Select any <strong>reconciliation finding</strong> from the queue to open its forensic comparison and React Flow dependency chain.
              </p>
            )}

            {findingQ.data && (
              <div className="space-y-5">
                <div className="rounded-lg border border-slate-200 bg-slate-50 p-4 space-y-2">
                  <div className="flex items-center justify-between">
                    <Badge variant={findingQ.data.severity} className="uppercase">{findingQ.data.severity} risk</Badge>
                    <span className="text-xs font-mono text-slate-500">{findingQ.data.period_key}</span>
                  </div>
                  <p className="text-sm font-medium text-slate-900">{findingQ.data.summary_text}</p>
                  <div className="grid grid-cols-3 gap-3 pt-2 text-xs tabular-nums">
                    <div className="rounded bg-white p-2.5 border border-slate-200">
                      <div className="text-slate-500">{findingQ.data.left_source_label}</div>
                      <div className="text-base font-semibold mt-0.5">{formatINR(findingQ.data.left_value_paise)}</div>
                    </div>
                    <div className="rounded bg-white p-2.5 border border-slate-200">
                      <div className="text-slate-500">{findingQ.data.right_source_label}</div>
                      <div className="text-base font-semibold mt-0.5">{formatINR(findingQ.data.right_value_paise)}</div>
                    </div>
                    <div className="rounded bg-indigo-50 p-2.5 border border-indigo-200">
                      <div className="text-indigo-700">Differs By</div>
                      <div className="text-base font-bold text-indigo-900 mt-0.5">{formatINR(findingQ.data.difference_paise)}</div>
                    </div>
                  </div>
                </div>

                {/* React Flow Dependency Graph */}
                <div className="space-y-1.5">
                  <h4 className="text-xs font-semibold uppercase tracking-wider text-slate-500">
                    Affected Forms Chain (Click a prepared form node to inspect)
                  </h4>
                  <AffectedFormsGraph
                    nodes={findingQ.data.affected_graph.nodes}
                    edges={findingQ.data.affected_graph.edges}
                  />
                </div>

                {/* Source Vouchers */}
                {findingQ.data.source_vouchers.length > 0 && (
                  <div className="space-y-1.5">
                    <h4 className="text-xs font-semibold uppercase tracking-wider text-slate-500">
                      Source Tally Vouchers ({findingQ.data.source_vouchers.length})
                    </h4>
                    <div className="max-h-36 overflow-y-auto rounded border border-slate-200 divide-y divide-slate-100 text-xs">
                      {findingQ.data.source_vouchers.map((v) => (
                        <div key={v.id} className="flex items-center justify-between px-3 py-2">
                          <span>
                            <strong>{v.voucher_number}</strong> ({v.voucher_type}) • {v.voucher_date}
                          </span>
                          <span className="tabular-nums font-medium">{formatINR(v.total_amount_paise)}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                )}

                {/* Role-gated Action Bar */}
                {selectedItemId && (
                  <div className="border-t border-slate-200 pt-4 space-y-3">
                    <Input
                      value={reasonText}
                      onChange={(e) => setReasonText(e.target.value)}
                      placeholder="Enter reason or client question (required for Accept Difference / Ask Client / Reject)..."
                    />
                    <div className="flex flex-wrap gap-2">
                      {canApprove && (
                        <Button size="sm" onClick={() => void runAction(selectedItemId, 'accept_difference', reasonText)}>
                          <CheckCircle2 className="h-3.5 w-3.5" />
                          Accept Difference (CA)
                        </Button>
                      )}
                      {canReview && (
                        <Button size="sm" variant="outline" onClick={() => void runAction(selectedItemId, 'ask_client', reasonText)}>
                          <HelpCircle className="h-3.5 w-3.5" />
                          Ask Client
                        </Button>
                      )}
                      {canReview && (
                        <Button size="sm" variant="destructive" onClick={() => void runAction(selectedItemId, 'reject', reasonText)}>
                          <XCircle className="h-3.5 w-3.5" />
                          Reject
                        </Button>
                      )}
                    </div>
                  </div>
                )}
              </div>
            )}
          </CardContent>
        </Card>
      </div>
      )}
    </div>
  );
}
