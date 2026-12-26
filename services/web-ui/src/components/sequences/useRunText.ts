import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

import { parseDuration, type RunLogEntry } from '@/api/sequences';
import { lasting } from '@/components/batch/text';
import { useTagInfo } from './useTagInfo';

const ENGINE_CHANGED = 'the engine changed (a restart or a failover)';
const SIGNS: [RegExp, string][] = [[/==/g, '='], [/!=/g, '≠'], [/>=/g, '≥'], [/<=/g, '≤']];

/**
 * What the engine writes in English (internal/sequences), said again in the reader's words and with the tags by name.
 * What is not a known sentence is shown as it came.
 */
export function useRunText() {
    const { t } = useTranslation();
    const tag = useTagInfo();
    return useMemo(() => {
        /** A condition as people read it: "Portata < 1", not "t3 < 1". */
        const condition = (expr: string) =>
            SIGNS.reduce((s, [re, to]) => s.replace(re, to), expr.replace(/\bt(\d+)\b/g, (_, id: string) => tag.name(Number(id))));

        /** Why a write did not go through. */
        const writeError = (e: string): string => {
            if (/^timeout: driver did not respond/.test(e)) return t('auto.error_timeout');
            const m = /^(?:interlock_blocked: )?interlock "(.*?)": (.*): (tripped.*|permissive .*)$/.exec(e);
            if (!m) return e;
            const key = m[3].startsWith('permissive is false') ? 'missing' : m[3].startsWith('permissive') ? 'unknown' : m[3] === 'tripped' ? 'tripped' : 'latched';
            return t(`sequences.run.blocked_${key}`, { interlock: m[1], condition: m[2] });
        };

        /** Why a step failed: its name apart, because the page often shows it already. */
        const stepReason = (r: string): { step: string; why: string } | null => {
            const late = /^step "(.*)": "(.*)" not true within (\S+)$/.exec(r);
            if (late) {
                const ms = parseDuration(late[3]);
                return { step: late[1], why: t('sequences.run.not_true', { cond: condition(late[2]), time: ms === null ? late[3] : lasting(ms / 1000) }) };
            }
            const refused = /^step "(.*?)": write refused: (?:tag (\d+): )?(.*)$/.exec(r);
            if (!refused) return null;
            const why = writeError(refused[3]);
            return { step: refused[1], why: refused[2] ? t('sequences.run.refused', { tag: tag.name(Number(refused[2])), why }) : why };
        };

        /** Why the run is held or ended, as a sentence of its own. */
        const outcome = (r: string, how: 'held' | 'ended'): string => {
            if (r === 'operator') return t(`sequences.run.${how}_by_operator`);
            if (r === ENGINE_CHANGED) return t(`sequences.run.${how}_restart`);
            const s = stepReason(r);
            return s ? t('sequences.run.at_step', { name: s.step, why: s.why }) : t(`sequences.run.${how}`, { reason: r });
        };

        /** What a log entry adds to its kind and its step ('' when nothing). */
        const logDetail = (ev: RunLogEntry, stepName: string | undefined): string => {
            const d = ev.detail;
            if (!d || d === stepName) return '';
            if (d === 'operator' || d.startsWith('api:user')) return t('sequences.run.by_operator');
            if (d.startsWith('rule')) return t('sequences.run.by_rule');
            if (d === ENGINE_CHANGED) return t('sequences.run.server_stopped');
            if (ev.kind === 'engine_changed') return t(`sequences.seq.on_restart_${d}`, { defaultValue: d });
            if (ev.kind === 'writes_unconfirmed') return t('sequences.run.unconfirmed');
            const counts = /^(\d+) written, (\d+) refused$/.exec(d);
            if (counts) return t('sequences.run.counts', { written: counts[1], refused: counts[2] });
            if (ev.kind === 'abort_writes') {
                return d.split(/; (?=t\d+=)/).map((w) => {
                    const m = /^t(\d+)=(\S+) (?:ok|refused: (.*))$/.exec(w);
                    if (!m) return w;
                    const id = Number(m[1]);
                    const p = { tag: tag.name(id), value: tag.value(id, Number(m[2])) };
                    return m[3] === undefined ? t('sequences.run.write_done', p) : t('sequences.run.write_failed', { ...p, error: writeError(m[3]) });
                }).join('; ');
            }
            return stepReason(d)?.why ?? d;
        };
        return { condition, writeError, stepReason, outcome, logDetail };
    }, [t, tag]);
}
