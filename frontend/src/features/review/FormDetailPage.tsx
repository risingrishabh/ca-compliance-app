import { useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, Download, Edit3, Info } from 'lucide-react';
import { reviewApi } from '@/api/review';
import type { PreparedFormField } from '@/api/tally';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR, parseINRToPaise } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

export function FormDetailPage() {
  const { preparedFormId = '' } = useParams();
  const [searchParams] = useSearchParams();
  const reviewItemId = searchParams.get('review_item_id') ?? '';
  const { session } = useAuth();
  const queryClient = useQueryClient();

  const [selectedField, setSelectedField] = useState<PreparedFormField | null>(null);
  const [editMode, setEditMode] = useState(false);
  const [draftEdits, setDraftEdits] = useState<Record<string, string>>({});
  const [preview, setPreview] = useState<Awaited<ReturnType<typeof reviewApi.previewEdit>> | null>(null);
  const [reason, setReason] = useState('');
  const [ackNumber, setAckNumber] = useState('');
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const formQ = useQuery({
    queryKey: ['form-detail', preparedFormId],
    queryFn: () => reviewApi.getFormDetail(preparedFormId),
    enabled: Boolean(preparedFormId),
  });

  const form = formQ.data;
  const canApprove = Boolean(session?.permissions.can_approve_form);

  const collectEditedFields = () =>
    Object.entries(draftEdits)
      .filter(([, val]) => val.trim() !== '')
      .map(([field_key, val]) => ({ field_key, value_paise: parseINRToPaise(val) }));

  const handlePreviewEdit = async () => {
    if (!reviewItemId) return;
    setErrorMsg(null);
    try {
      const res = await reviewApi.previewEdit(reviewItemId, collectEditedFields());
      setPreview(res);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Preview failed');
    }
  };

  const handleEditAndApprove = async () => {
    if (!reviewItemId) {
      setErrorMsg('Open this form from the Review Queue to execute Edit & Approve.');
      return;
    }
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const edited_fields = collectEditedFields();
      const res = await reviewApi.executeAction(reviewItemId, {
        action: edited_fields.length > 0 ? 'edit_and_approve' : 'approve',
        reason: reason || 'Approved by Partner CA',
        edited_fields,
      });
      setEditMode(false);
      setDraftEdits({});
      setPreview(null);
      const reverted = res.downstream_reverted_form_ids?.length ?? 0;
      setStatusMsg(
        reverted > 0
          ? `Approved! Recalculated and reverted ${reverted} downstream dependent form(s) back to Under Review.`
          : 'Form approved and locked for filing.',
      );
      await queryClient.invalidateQueries({ queryKey: ['form-detail', preparedFormId] });
      await queryClient.invalidateQueries({ queryKey: ['review-queue'] });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Approval failed');
    }
  };

  const handleMarkFiled = async () => {
    if (!ackNumber.trim()) return;
    setErrorMsg(null);
    try {
      await reviewApi.markFormFiled(preparedFormId, new Date().toISOString().slice(0, 10), ackNumber.trim());
      setStatusMsg(`Recorded filing acknowledgement ${ackNumber.trim()}.`);
      await queryClient.invalidateQueries({ queryKey: ['form-detail', preparedFormId] });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Could not mark filed');
    }
  };

  if (formQ.isLoading || !form) {
    return <p className="text-sm text-slate-500">Loading prepared form...</p>;
  }

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <Link to="/review-queue" className="text-xs text-indigo-700 hover:underline">
            ← Back to Review Queue
          </Link>
          <div className="flex items-center gap-2.5 mt-1">
            <h1 className="text-2xl font-semibold tracking-tight text-slate-900">
              {form.form_label} — {form.period_key}
            </h1>
            <Badge variant="outline">Rev {form.revision}</Badge>
            <Badge variant={form.status === 'filed' || form.status === 'approved' ? 'low' : 'default'} className="capitalize">
              {form.status.replace('_', ' ')}
            </Badge>
            {form.is_impacted && <Badge variant="high">Upstream Impacted</Badge>}
          </div>
          {form.is_impacted && <p className="text-xs text-red-700 mt-1">{form.impact_reason}</p>}
        </div>

        <div className="flex items-center gap-2">
          <a href={`/api/v1/forms/${form.id}/artifact`} target="_blank" rel="noreferrer">
            <Button variant="outline" size="sm">
              <Download className="h-4 w-4" />
              Download Artifact
            </Button>
          </a>
          {canApprove && reviewItemId && form.status !== 'filed' && (
            <Button size="sm" variant={editMode ? 'secondary' : 'default'} onClick={() => setEditMode(!editMode)}>
              <Edit3 className="h-4 w-4" />
              {editMode ? 'Cancel Edit' : 'CA Edit & Approve'}
            </Button>
          )}
        </div>
      </div>

      {statusMsg && <div className="rounded-md border border-emerald-200 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-800">{statusMsg}</div>}
      {errorMsg && <div className="rounded-md border border-red-200 bg-red-50 px-4 py-2.5 text-sm text-red-700">{errorMsg}</div>}

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-5">
        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle>Form Cells &amp; Provenance (Click any row to inspect formula)</CardTitle>
            <CardDescription>Changed cells highlight previous value vs new value in amber; missing cells in red.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {(form.fields ?? []).map((f) => {
              const changed = f.previous_value_paise !== undefined && f.previous_value_paise !== null && f.previous_value_paise !== f.value_paise;
              return (
                <div
                  key={f.field_key}
                  onClick={() => setSelectedField(f)}
                  className={`flex items-center justify-between gap-4 rounded-lg border px-3.5 py-2.5 text-sm cursor-pointer ${
                    f.is_missing
                      ? 'border-red-300 bg-red-50/60'
                      : changed
                        ? 'border-amber-300 bg-amber-50/70'
                        : 'border-slate-200 hover:bg-slate-50'
                  }`}
                >
                  <div>
                    <div className="text-[11px] uppercase text-slate-400">{f.section_name}</div>
                    <div className="font-medium text-slate-900">{f.label}</div>
                    {changed && (
                      <div className="text-xs text-amber-800 tabular-nums">
                        Previous: {formatINR(f.previous_value_paise!)} → New: {formatINR(f.value_paise)}
                      </div>
                    )}
                  </div>
                  <div className="flex items-center gap-3">
                    {editMode ? (
                      <Input
                        className="w-36 text-right tabular-nums"
                        placeholder={(f.value_paise / 100).toFixed(2)}
                        value={draftEdits[f.field_key] ?? ''}
                        onClick={(e) => e.stopPropagation()}
                        onChange={(e) => setDraftEdits((prev) => ({ ...prev, [f.field_key]: e.target.value }))}
                      />
                    ) : (
                      <span className="font-semibold tabular-nums text-slate-900">
                        {f.value_text ? f.value_text : formatINR(f.value_paise)}
                      </span>
                    )}
                  </div>
                </div>
              );
            })}

            {editMode && (
              <div className="pt-4 border-t border-slate-200 space-y-3">
                <Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder="Audit reason for CA edit..." />
                <div className="flex flex-wrap gap-2">
                  <Button variant="outline" onClick={() => void handlePreviewEdit()}>
                    Preview Downstream Recalculation
                  </Button>
                  <Button onClick={() => void handleEditAndApprove()}>
                    <CheckCircle2 className="h-4 w-4" />
                    Apply Edits, Recalculate Dependent Forms &amp; Approve
                  </Button>
                </div>

                {preview && (
                  <div className="rounded-lg border border-amber-300 bg-amber-50/70 p-3.5 text-xs space-y-2">
                    <div className="font-semibold text-amber-900">
                      Pre-Commit Recalculation Preview ({preview.self_changes?.length ?? 0} cell changes, {preview.downstream_impact?.length ?? 0} downstream form(s) affected)
                    </div>
                    {(preview.self_changes ?? []).map((c) => (
                      <div key={c.field_key} className="flex justify-between text-amber-900 tabular-nums">
                        <span>{c.label || c.field_key}</span>
                        <span>{formatINR(c.old_value_paise)} → <strong>{formatINR(c.new_value_paise)}</strong></span>
                      </div>
                    ))}
                    {(preview.downstream_impact ?? []).map((ds) => (
                      <div key={ds.prepared_form_id} className="border-t border-amber-200 pt-2 space-y-1">
                        <div className="font-medium text-amber-950">
                          Downstream {ds.form_code} ({ds.period_key}) — {ds.will_revert_to_under_review ? 'Will revert from Approved → Under Review' : `Status: ${ds.current_status}`}
                        </div>
                        {(ds.recalculated_cells ?? []).map((rc) => (
                          <div key={rc.field_key} className="flex justify-between pl-2 text-amber-900 tabular-nums">
                            <span>{rc.label}</span>
                            <span>{formatINR(rc.old_value_paise)} → <strong>{formatINR(rc.new_value_paise)}</strong></span>
                          </div>
                        ))}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {form.status === 'approved' && (
              <div className="pt-4 border-t border-slate-200 flex items-center gap-2">
                <Input value={ackNumber} onChange={(e) => setAckNumber(e.target.value)} placeholder="Enter Portal ARN / Acknowledgement Number..." />
                <Button onClick={() => void handleMarkFiled()}>Mark Filed</Button>
              </div>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Info className="h-4 w-4 text-indigo-600" />
              Cell Provenance Inspector
            </CardTitle>
            <CardDescription>Exact deterministic formula &amp; contributing Tally voucher IDs.</CardDescription>
          </CardHeader>
          <CardContent className="text-sm space-y-3">
            {!selectedField ? (
              <p className="text-xs text-slate-500">Click any cell on the left to inspect its provenance.</p>
            ) : (
              <>
                <div>
                  <div className="text-xs text-slate-500">Field Key</div>
                  <div className="font-mono text-xs font-semibold">{selectedField.field_key}</div>
                </div>
                <div>
                  <div className="text-xs text-slate-500">Deterministic Formula</div>
                  <div className="rounded bg-slate-100 p-2 font-mono text-xs text-slate-800">
                    {selectedField.formula_description}
                  </div>
                </div>
                <div>
                  <div className="text-xs text-slate-500">
                    Source Tally Vouchers ({selectedField.source_voucher_ids?.length ?? 0})
                  </div>
                  <div className="space-y-1 mt-1 max-h-40 overflow-y-auto">
                    {(selectedField.source_voucher_ids ?? []).map((vid) => (
                      <div key={vid} className="font-mono text-[11px] text-slate-600 bg-slate-50 px-2 py-1 rounded">
                        {vid}
                      </div>
                    ))}
                  </div>
                </div>
              </>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
