import axios from 'axios';
import type { TFunction } from 'i18next';
import { toast } from 'sonner';
import { tagsApi, type TagDeletion } from '@/api/tags';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import type { Tag } from '@/types';
import { namesText, usesText } from './tagUse';

const heldText = (t: TFunction, hold: string, names: string[]) => t('tagUse.held', { hold, tags: namesText(t, names) });

/** Asks, saying what will miss the tag, and deletes it. True when it is gone. */
export async function deleteTag(t: TFunction, tag: Tag): Promise<boolean> {
    try {
        const uses = await tagsApi.usage(tag.id);
        const description = uses.length > 0 ? t('tagUse.delete_used', { uses: usesText(t, uses) }) : t('tagUse.delete_free');
        if (!(await confirmAction({ title: t('tagUse.delete_title', { name: tag.alias }), description, confirmLabel: t('common.delete'), destructive: true }))) return false;
        await tagsApi.delete(tag.id, uses.length > 0);
        return true;
    } catch (err) {
        const hold = axios.isAxiosError<{ hold?: string }>(err) ? err.response?.data?.hold : undefined;
        if (hold) toast.error(t('feedback.delete_tag_failed'), { description: heldText(t, hold, [tag.alias]), duration: 10_000 });
        else showApiError(err, t('feedback.delete_tag_failed'));
        return false;
    }
}

/** Says which tags are still there, and the legal hold that keeps them. */
function sayHeld(t: TFunction, held: TagDeletion['held']) {
    const byHold = new Map<string, string[]>();
    for (const { hold, alias } of held) byHold.set(hold, [...(byHold.get(hold) ?? []), alias]);
    toast.error(t('tagUse.not_deleted', { count: held.length }), {
        description: [...byHold].map(([hold, names]) => heldText(t, hold, names)).join(' '), duration: 10_000,
    });
}

/** Deletes many tags: first the ones nothing uses, then, if so asked, the others. The ids of those that are gone. */
export async function deleteTags(t: TFunction, ids: number[]): Promise<number[]> {
    if (!(await confirmAction({ title: t('ask.delete_tags', { count: ids.length }), description: t('tagUse.delete_many_text'), confirmLabel: t('common.delete'), destructive: true }))) return [];
    const gone: number[] = [], held: TagDeletion['held'] = [];
    const run = async (some: number[], force: boolean) => {
        const answer = await tagsApi.deleteMany(some, force);
        held.push(...answer.held);
        // One that somebody else had already deleted is named nowhere in the answer.
        const left = new Set([...answer.in_use, ...answer.held].map((tag) => tag.id));
        gone.push(...some.filter((id) => !left.has(id)));
        return answer.in_use.map((tag) => tag.id);
    };
    try {
        const inUse = await run(ids, false);
        if (inUse.length > 0 && await confirmAction({ title: t('tagUse.delete_in_use_title', { count: inUse.length }), description: t('tagUse.delete_in_use_text'), confirmLabel: t('common.delete'), destructive: true })) {
            await run(inUse, true);
        }
    } catch (err) {
        showApiError(err, t('tagUse.not_deleted', { count: ids.length - gone.length - held.length }));
    }
    if (gone.length > 0) toast.success(t('tagUse.deleted', { count: gone.length }));
    if (held.length > 0) sayHeld(t, held);
    return gone;
}
