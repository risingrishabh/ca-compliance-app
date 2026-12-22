import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';

export type StreamStatus = 'connecting' | 'live' | 'offline';

/**
 * Connects to the Go Server-Sent Events endpoint (/api/v1/events/stream)
 * and invalidates matching TanStack Query caches on real-time events.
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
    });

    es.addEventListener('tally_sync.completed', () => {
      void queryClient.invalidateQueries({ queryKey: ['tally'] });
    });

    es.addEventListener('reconciliation.completed', () => {
      void queryClient.invalidateQueries({ queryKey: ['findings'] });
      void queryClient.invalidateQueries({ queryKey: ['review-overview'] });
    });

    es.addEventListener('alert.new_form_applicable', () => {
      void queryClient.invalidateQueries({ queryKey: ['calendar'] });
      void queryClient.invalidateQueries({ queryKey: ['review-queue'] });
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
