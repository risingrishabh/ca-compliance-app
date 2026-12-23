import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';

export type StreamStatus = 'connecting' | 'live' | 'offline';

interface TauriInternals {
  invoke?: (cmd: string, args?: Record<string, unknown>) => Promise<unknown>;
}

function notifyDesktop(title: string, body: string) {
  const tauri = (window as unknown as { __TAURI_INTERNALS__?: TauriInternals }).__TAURI_INTERNALS__;
  if (tauri?.invoke) {
    void tauri.invoke('send_desktop_notification', { title, body }).catch(() => {});
  }
}

/**
 * Connects to the Go Server-Sent Events endpoint (/api/v1/events/stream)
 * and invalidates matching TanStack Query caches on real-time events.
 * When running inside the offline Windows Tauri app, also dispatches native OS notifications.
 */
export function useEventStream(enabled: boolean): StreamStatus {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<StreamStatus>('connecting');

  useEffect(() => {
    if (!enabled) {
      setStatus('offline');
      return;
    }

    const es = new EventSource('/api/v1/events/stream', { withCredentials: true });

    es.addEventListener('connected', () => {
      setStatus('live');
    });

    es.addEventListener('review_queue.updated', () => {
      void queryClient.invalidateQueries({ queryKey: ['review-queue'] });
      void queryClient.invalidateQueries({ queryKey: ['review-overview'] });
      notifyDesktop('CA Review Queue Updated', 'A review item or client query response requires attention.');
    });

    es.addEventListener('tally_sync.completed', () => {
      void queryClient.invalidateQueries({ queryKey: ['tally'] });
    });

    es.addEventListener('reconciliation.completed', () => {
      void queryClient.invalidateQueries({ queryKey: ['findings'] });
      void queryClient.invalidateQueries({ queryKey: ['review-overview'] });
      notifyDesktop('Reconciliation Completed', 'Updated compliance findings are ready for CA review.');
    });

    es.addEventListener('alert.new_form_applicable', () => {
      void queryClient.invalidateQueries({ queryKey: ['calendar'] });
      void queryClient.invalidateQueries({ queryKey: ['review-queue'] });
      notifyDesktop('New Compliance Obligation Triggered', 'A statutory threshold was crossed and a new form was added.');
    });

    es.onerror = () => {
      setStatus('offline');
    };

    return () => {
      es.close();
    };
  }, [enabled, queryClient]);

  return status;
}
