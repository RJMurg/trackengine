// A small in-memory TTL cache. It stores promises, so concurrent requests for
// the same key share one upstream call. Failed loads are never cached.
export class TtlCache {
    #entries = new Map<string, { value: Promise<unknown>; expires: number }>();
    #maxEntries: number;

    constructor(maxEntries = 500) {
        this.#maxEntries = maxEntries;
    }

    getOrLoad<T>(key: string, ttlMs: number, load: () => Promise<T>): Promise<T> {
        const now = Date.now();
        const entry = this.#entries.get(key);

        if (entry && entry.expires > now) {
            return entry.value as Promise<T>;
        }

        const value = load();
        this.#entries.delete(key);
        this.#entries.set(key, { value, expires: now + ttlMs });
        value.catch(() => {
            if (this.#entries.get(key)?.value === value) {
                this.#entries.delete(key);
            }
        });

        // Maps iterate in insertion order, so the first key is the oldest
        while (this.#entries.size > this.#maxEntries) {
            const oldest = this.#entries.keys().next().value as string;
            this.#entries.delete(oldest);
        }

        return value;
    }

    clear(): void {
        this.#entries.clear();
    }
}
