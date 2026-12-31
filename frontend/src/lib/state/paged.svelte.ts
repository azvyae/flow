// A list that arrives in pages (200 rows at a time) as the user scrolls to them.
//   const songs = new Paged((offset, limit) => api.library.tracks({ ...query, offset, limit }));
//   songs.ensure(start, end);   // ask for the pages a window needs
//   songs.get(index);           // the row, or undefined while its page is on the way
import { SvelteMap } from 'svelte/reactivity';
import { pagesForRange } from '$lib/virtual';

export class Paged<T> {
  /** -1 until the first page has answered */
  total = $state(-1);
  error = $state<unknown>(null);
  readonly pageSize: number;
  #pages = new SvelteMap<number, T[]>();
  #pending = new Set<number>();
  #load: (offset: number, limit: number) => Promise<{ items: T[]; total: number }>;

  constructor(load: (offset: number, limit: number) => Promise<{ items: T[]; total: number }>, pageSize = 200) {
    this.#load = load;
    this.pageSize = pageSize;
  }

  get(index: number): T | undefined {
    return this.#pages.get(Math.floor(index / this.pageSize))?.[index % this.pageSize];
  }

  /** Loads the pages that cover rows [start, end), once each. */
  ensure(start: number, end: number) {
    for (const page of pagesForRange(start, Math.max(end, start + 1), this.pageSize)) {
      if (this.#pages.has(page) || this.#pending.has(page)) continue;
      this.#pending.add(page);
      this.#load(page * this.pageSize, this.pageSize)
        .then((result) => {
          this.#pages.set(page, result.items);
          this.total = result.total;
          this.error = null;
        })
        .catch((error) => (this.error = error))
        .finally(() => this.#pending.delete(page));
    }
  }

  /** After an error: forget it and ask again. */
  retry(start: number, end: number) {
    this.error = null;
    this.ensure(start, end);
  }
}
