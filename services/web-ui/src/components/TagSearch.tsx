import * as React from "react"
import { Check, ChevronsUpDown, Search } from "@/components/icons"

import { cn } from "@/lib/utils"
import { Button } from "@/components/ui/button"
import {
    Popover,
    PopoverContent,
    PopoverTrigger,
} from "@/components/ui/popover"
import { Tag } from "@/types"
import { useTranslation } from "react-i18next"

interface TagSearchProps {
    tags: Tag[]
    onSelect: (tag: Tag) => void
    selectedTags: number[]
    onSelectTags?: (tags: Tag[]) => void
    onClear?: () => void
}

export function TagSearch({ tags, onSelect, selectedTags, onSelectTags, onClear }: TagSearchProps) {
    const { t } = useTranslation()
    const [open, setOpen] = React.useState(false)
    const [searchQuery, setSearchQuery] = React.useState("")
    const listRef = React.useRef<HTMLDivElement>(null)

    const filteredTags = React.useMemo(() => {
        if (!searchQuery) return tags;
        const lowerQuery = searchQuery.toLowerCase();
        return tags.filter(tag =>
            (tag.alias && tag.alias.toLowerCase().includes(lowerQuery)) ||
            (tag.code && tag.code.toLowerCase().includes(lowerQuery)) ||
            tag.id.toString().includes(lowerQuery)
        );
    }, [tags, searchQuery]);

    const handleSelect = (tag: Tag) => {
        onSelect(tag);
        setOpen(false);
        setSearchQuery("");
    };

    const handleSelectAll = () => {
        if (onSelectTags) {
            onSelectTags(filteredTags);
            setOpen(false);
            setSearchQuery("");
        }
    };

    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <Button
                    variant="outline"
                    role="combobox"
                    aria-expanded={open}
                    className="w-full justify-between"
                    disabled={tags.length === 0}
                >
                    <span className="truncate">
                        {tags.length === 0 ? t('tagSearch.no_tags') : t('tagSearch.select_placeholder')}
                    </span>
                    <ChevronsUpDown size={16} className="shrink-0 text-muted-foreground" />
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[min(25rem,calc(100vw-2rem))] p-0" align="start">
                <div className="flex max-h-[25rem] flex-col">
                    <div className="flex items-center border-b px-3">
                        <Search size={16} className="mr-2 shrink-0 text-muted-foreground" />
                        <input
                            className="h-11 w-full bg-transparent text-sm outline-hidden placeholder:text-muted-foreground max-sm:text-base"
                            aria-label={t('tagSearch.search_placeholder')}
                            placeholder={t('tagSearch.search_placeholder')}
                            value={searchQuery}
                            onChange={(e) => setSearchQuery(e.target.value)}
                            autoFocus
                        />
                    </div>

                    {(onSelectTags || onClear) && (
                        <div className="flex items-center justify-between border-b px-1 py-1">
                            {onSelectTags && (
                                <Button
                                    variant="ghost"
                                    size="sm"
                                    onClick={handleSelectAll}
                                    disabled={filteredTags.length === 0}
                                >
                                    {t('tagSearch.select_all', { count: filteredTags.length })}
                                </Button>
                            )}
                            {onClear && (
                                <Button
                                    variant="ghost"
                                    size="sm"
                                    className="ml-auto"
                                    onClick={() => {
                                        onClear();
                                        setOpen(false);
                                    }}
                                >
                                    {t('tagSearch.deselect_all')}
                                </Button>
                            )}
                        </div>
                    )}

                    <div
                        ref={listRef}
                        className="overflow-y-auto overflow-x-hidden p-1"
                    >
                        {filteredTags.length === 0 ? (
                            <div className="py-6 text-center text-sm text-muted-foreground">
                                {t('tagSearch.no_match')}
                            </div>
                        ) : (
                            <div className="flex flex-col gap-0.5">
                                <div className="px-2 py-1.5 text-xs font-medium text-muted-foreground">
                                    {t('tagSearch.available')}
                                </div>
                                {filteredTags.map((tag) => {
                                    const isSelected = selectedTags.includes(tag.id)
                                    return (
                                        <button
                                            key={tag.id}
                                            type="button"
                                            aria-pressed={isSelected}
                                            onClick={() => handleSelect(tag)}
                                            className={cn(
                                                "flex w-full items-center gap-3 rounded-sm px-2 py-1.5 text-left text-sm hover:bg-accent max-sm:min-h-11",
                                                isSelected && "bg-primary/8"
                                            )}
                                        >
                                            <span className="min-w-0 flex-1">
                                                <span className="block truncate font-medium">{tag.alias || t('tagSearch.unnamed')}</span>
                                                <span className="block truncate font-mono text-xs text-muted-foreground">{tag.code}</span>
                                            </span>
                                            <span className="shrink-0 text-xs text-muted-foreground">{tag.data_type}</span>
                                            {isSelected && <Check size={16} className="shrink-0 text-primary" />}
                                        </button>
                                    )
                                })}
                            </div>
                        )}
                    </div>
                </div>
            </PopoverContent>
        </Popover>
    )
}
