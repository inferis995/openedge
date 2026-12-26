import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { cmmsApi, type WOAction, type WorkOrder } from '@/api/buildings';
import { apiError } from '@/lib/buildings';

/** One work order and what can be done to it: the office's window and the technician's phone share it. */
export function useWorkOrder(id: number, { withParts = false }: { withParts?: boolean } = {}) {
    const qc = useQueryClient();
    const wo = useQuery({ queryKey: ['cmms-wo', id], queryFn: () => cmmsApi.workOrder(id) });
    const parts = useQuery({ queryKey: ['cmms-parts'], queryFn: cmmsApi.parts, enabled: withParts });
    const done = (w: WorkOrder) => {
        qc.setQueryData(['cmms-wo', id], w);
        qc.invalidateQueries({ queryKey: ['cmms-wos'] });
        qc.invalidateQueries({ queryKey: ['cmms-kpis'] });
    };
    const onError = (e: unknown) => toast.error(apiError(e));
    const act = useMutation({
        mutationFn: (x: { action: WOAction; notes: string; assignee: string }) => cmmsApi.act(id, x.action, { notes: x.notes, assignee: x.assignee }),
        onSuccess: done, onError,
    });
    const check = useMutation({ mutationFn: (x: { item: number; done: boolean }) => cmmsApi.check(id, x.item, x.done), onSuccess: done, onError });
    const labor = useMutation({ mutationFn: (hours: number) => cmmsApi.addLabor(id, hours), onSuccess: done, onError });
    const usePart = useMutation({
        mutationFn: (x: { part: number; qty: number }) => cmmsApi.usePart(id, x.part, x.qty),
        // The stock written next to each part went down.
        onSuccess: (w) => { done(w); qc.invalidateQueries({ queryKey: ['cmms-parts'] }); },
        onError,
    });
    const photo = useMutation({
        mutationFn: (f: File) => cmmsApi.addPhoto(id, f),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['cmms-wo', id] }),
        onError,
    });
    return { wo, parts, act, check, labor, usePart, photo };
}

/** The time, moving on by itself twice a minute while `running`. */
export function useNow(running: boolean): number {
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        if (!running) return;
        const id = window.setInterval(() => setNow(Date.now()), 30_000);
        return () => window.clearInterval(id);
    }, [running]);
    return now;
}
