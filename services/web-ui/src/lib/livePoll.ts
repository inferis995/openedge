/**
 * How often a page reads again by itself: every `ms` once it has its data,
 * slowly until then. A failed read starts over from "loading", and at the
 * page's own pace the message of what went wrong would come and go.
 */
export const livePoll = (ms: number) => (q: { state: { data?: unknown } }) => (q.state.data === undefined ? 30_000 : ms);
