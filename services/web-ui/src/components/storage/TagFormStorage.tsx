import type { CreateTagDto } from '@/types';
import { storageOfTag, tagFields } from '@/lib/storageSettings';
import { StorageFields } from './StorageFields';
import { useTagStorage } from './useStorage';

/** The storage of a tag, in the form that makes or edits it. */
export function TagFormStorage({ tagId, value, onChange }: {
    /** null for a new tag. */
    tagId: number | null;
    value: Partial<CreateTagDto>;
    onChange: (v: Partial<CreateTagDto>) => void;
}) {
    const { data } = useTagStorage(tagId);
    return (
        <StorageFields value={storageOfTag(value)} onChange={(v) => onChange(tagFields(v))}
            tag={{ data_type: value.data_type ?? 'REAL', unit: value.eu_unit ?? '' }} now={data?.tags.find((x) => x.id === tagId)}
            defaultMaxS={data?.default_max_interval_s} retentionDays={data?.retention_days} />
    );
}
