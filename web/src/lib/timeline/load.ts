/** Shared prefetch threshold for time-scaled columns and content-sized feed rows. */
export function timelineEdges(
 visibleStart: number, visibleEnd: number, loadedStart: number, loadedEnd: number, margin: number
) {
 return { before: visibleStart - margin < loadedStart, after: visibleEnd + margin > loadedEnd };
}

/** Reuse the complete overlap; scrolling only needs the newly exposed intervals. */
export function uncoveredTimelineRanges(
 start: number, end: number, loaded?: { start: number; end: number } | null
): { start: number; end: number }[] {
 if (!loaded || loaded.end <= start || loaded.start >= end) return [{ start, end }];
 const ranges: { start: number; end: number }[] = [];
 if (start < loaded.start) ranges.push({ start, end: loaded.start });
 if (end > loaded.end) ranges.push({ start: loaded.end, end });
 return ranges;
}

/** Fair, bounded paging: every source gets a first page before dense sources continue. */
export async function loadStreamPages<T, S = string>(
 streams: S[], signal: AbortSignal,
 fetchPage: (stream: S, cursor?: string) => Promise<{items:T[];next_cursor?:string|null}>,
 receive: (stream: S, items:T[], first:boolean, complete:boolean) => void,
 concurrency = 4
) {
 const queue=streams.map(stream=>({stream,cursor:undefined as string|undefined,retries:0}));
 const errors: unknown[]=[];
 let restarted = false;
 async function worker() {
  while(!signal.aborted) {
   const task=queue.shift();if(!task)return;
   try {
    const page=await fetchPage(task.stream,task.cursor);
    if(signal.aborted)return;
    receive(task.stream,page.items,!task.cursor,!page.next_cursor);
    if(page.next_cursor)queue.push({...task,cursor:page.next_cursor});
   } catch(error) {
    if(signal.aborted)return;
    if(task.cursor&&(error as {code?:string}).code==='cursor_expired'&&task.retries<3) {
     restarted = true;
     queue.push({...task,cursor:undefined,retries:task.retries+1});
    } else errors.push(error);
   }
  }
 }
 await Promise.all(Array.from({length:Math.min(Math.max(1, concurrency),queue.length)},worker));
 if(errors.length)throw errors[0];
 return { restarted };
}


/** Leave the first visible sources independent, then share one cursor per small group.
 * A quiet source is only known to be empty once its whole group has finished. */
export function loadTimelinePages<T extends { stream_id: string }>(
 streams: string[], signal: AbortSignal,
 fetchPage: (streams: string[], cursor?: string) => Promise<{ items: T[]; next_cursor?: string | null }>,
 receive: (stream: string, items: T[], first: boolean, complete: boolean) => void,
 concurrency = 4
) {
 const groups: string[][] = [];
 for (let i = 0; i < streams.length;) {
  const size = i < 2 || streams.length <= concurrency ? 1 : 8;
  groups.push(streams.slice(i, i + size));
  i += size;
 }
 return loadStreamPages(groups, signal, fetchPage, (group, items, first, complete) => {
  for (const id of group) {
   const rows = items.filter(item => item.stream_id === id);
   if (first || complete || rows.length) receive(id, rows, first, complete);
  }
 }, concurrency);
}
