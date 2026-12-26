/**
 * Around what the trend and the history show: a box on the page. Inside a panel
 * (an element with data-panel) it gives way to its lines, from edge to edge.
 */
const TABLE = 'rounded-lg border bg-card in-data-panel:rounded-none in-data-panel:border-x-0';

/** Around a table whose rows are cards on a phone. */
export const BOX = `${TABLE} sm:in-data-panel:-mx-4 max-sm:in-data-panel:border-y-0`;

/** Around a table that stays one there too. */
export const WIDE_BOX = `${TABLE} in-data-panel:-mx-4`;

/** Around a drawing, one of a few side by side: in a panel only a line above it. */
export const DRAWING_BOX = 'rounded-lg border bg-card in-data-panel:rounded-none in-data-panel:border-x-0 in-data-panel:border-b-0';

/** The box of a PageSkeleton, which is its child. */
export const BOX_LOADING = 'in-data-panel:-mx-4 in-data-panel:*:rounded-none in-data-panel:*:border-x-0';
