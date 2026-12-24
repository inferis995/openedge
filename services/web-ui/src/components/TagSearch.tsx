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
                    <ChevronsUpDown className="ml-2 size-4 shrink-0 opacity-50" />
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[400px] p-0" align="start">
                <div className="flex flex-col max-h-[400px]">
                    <div className="flex items-center border-b px-3">
                        <Search className="mr-2 size-4 shrink-0 opacity-50" />
                        <input
                            className="flex h-11 w-full rounded-md bg-transparent py-3 text-sm outline-hidden placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:opacity-50"
                            placeholder={t('tagSearch.search_placeholder')}
                            value={searchQuery}
                            onChange={(e) => setSearchQuery(e.target.value)}
                            autoFocus
                        />
                    </div>

                    {(onSelectTags || onClear) && (
                        <div className="flex items-center justify-between px-2 py-1 border-b bg-muted/30">
                            {onSelectTags && (
                                <Button
                                    variant="ghost"
                                    size="sm"
                                    className="h-9 sm:h-6 text-xs"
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
                                    className="h-9 sm:h-6 text-xs text-red-500 hover:text-red-600"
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
                                        <div
                                            key={tag.id}
                                            onClick={() => handleSelect(tag)}
                                            className={cn(
                                                "relative flex cursor-pointer select-none items-center rounded-sm px-2 py-1.5 text-sm outline-hidden hover:bg-accent hover:text-accent-foreground",
                                                isSelected && "opacity-70"
                                            )}
                                        >
                                            <div className="flex flex-col flex-1 mr-2">
                                                <span className="font-medium">{tag.alias || t('tagSearch.unnamed')}</span>
                                                <span className="text-xs text-muted-foreground">{tag.code} • {tag.data_type}</span>
                                            </div>
                                            {isSelected && <Check className="size-4 ml-auto" />}
                                        </div>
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
