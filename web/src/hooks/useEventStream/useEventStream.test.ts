import { afterEach, describe, expect, it, vi } from 'vitest';
import { getHealthQueryKey } from '@/api/@tanstack/react-query.gen';
import { act, FakeEventSource, renderHook } from '@/test-utils';
import { healthFixture } from '@/test-utils/handlers';
import { at } from '@/test-utils/time';
import { EVENT_STREAM_URL, useEventStream } from './useEventStream';

describe('useEventStream', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('goes live and writes each health event into the health query', () => {
    const { result, client } = renderHook(() => useEventStream());
    const source = FakeEventSource.latest();

    expect(source.url).toBe(EVENT_STREAM_URL);
    expect(result.current).toBe('connecting');

    act(() => source.emit('health', healthFixture));

    expect(result.current).toBe('live');
    expect(client.getQueryData(getHealthQueryKey())).toEqual(healthFixture);
  });

  it('keeps a newer event when an earlier health request finishes', async () => {
    const { client } = renderHook(() => useEventStream());
    const queryKey = getHealthQueryKey();
    const request = client.prefetchQuery({ queryKey, queryFn: () => Promise.resolve(healthFixture) });
    const fresh = { ...healthFixture, at: at(0) };

    act(() => FakeEventSource.latest().emit('health', fresh));
    await request;

    expect(client.getQueryData(queryKey)).toEqual(fresh);
  });

  it('ignores an event that does not match the spec', () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {});
    const { result, client } = renderHook(() => useEventStream());

    act(() => FakeEventSource.latest().emit('health', { status: 'exploded' }));

    expect(result.current).toBe('connecting');
    expect(client.getQueryData(getHealthQueryKey())).toBeUndefined();
    expect(logged).toHaveBeenCalledOnce();
  });

  it('reconnects with backoff after the stream drops', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useEventStream());
    const first = FakeEventSource.latest();

    act(() => first.fail());

    expect(result.current).toBe('reconnecting');
    expect(first.closed).toBe(true);
    expect(FakeEventSource.instances).toHaveLength(1);

    act(() => vi.advanceTimersByTime(1000));

    expect(FakeEventSource.instances).toHaveLength(2);

    act(() => FakeEventSource.latest().emit('health', healthFixture));

    expect(result.current).toBe('live');
  });

  it('reconnects when valid snapshots stop, even without a network error', () => {
    vi.useFakeTimers();
    const { result, unmount } = renderHook(() => useEventStream());
    const source = FakeEventSource.latest();

    act(() => vi.advanceTimersByTime(10_000));
    act(() => source.emit('health', healthFixture));
    act(() => vi.advanceTimersByTime(10_000));
    // An invalid event does not count as a snapshot.
    act(() => source.emit('health', {}));
    act(() => vi.advanceTimersByTime(4_999));
    expect(result.current).toBe('live');

    act(() => vi.advanceTimersByTime(1));
    expect(result.current).toBe('reconnecting');
    expect(source.closed).toBe(true);

    unmount();
    act(() => vi.advanceTimersByTime(30_000));
    expect(FakeEventSource.instances).toHaveLength(1);
  });

  it('closes the stream on unmount', () => {
    const { unmount } = renderHook(() => useEventStream());
    const source = FakeEventSource.latest();

    unmount();

    expect(source.closed).toBe(true);
  });
});
