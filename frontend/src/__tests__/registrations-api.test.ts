import { fetchMock } from './setup';
import { clearAuth } from '../api/client';
import { listRegistrations, REGISTRATIONS_MAX_PAGES, REGISTRATIONS_PAGE_SIZE } from '../api/registrations';

function rows(n: number, prefix: string): Array<{ id: string }> {
  return Array.from({ length: n }, (_, i) => ({ id: `${prefix}${i}` }));
}

function respond(body: unknown): { ok: boolean; status: number; json: () => Promise<unknown> } {
  return { ok: true, status: 200, json: () => Promise.resolve(body) };
}

describe('listRegistrations paging', () => {
  beforeEach(() => {
    fetchMock.mockReset();
    clearAuth();
  });

  test('page size is 50', () => {
    expect(REGISTRATIONS_PAGE_SIZE).toBe(50);
  });

  test('follows full pages until a short page and sends status, limit and offset', async () => {
    fetchMock
      .mockResolvedValueOnce(respond(rows(REGISTRATIONS_PAGE_SIZE, 'a')))
      .mockResolvedValueOnce(respond(rows(3, 'b')));

    const result = await listRegistrations('pending');

    expect(result).toHaveLength(REGISTRATIONS_PAGE_SIZE + 3);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[0][0]).toBe(`/api/registrations?status=pending&limit=${REGISTRATIONS_PAGE_SIZE}&offset=0`);
    expect(fetchMock.mock.calls[1][0]).toBe(
      `/api/registrations?status=pending&limit=${REGISTRATIONS_PAGE_SIZE}&offset=${REGISTRATIONS_PAGE_SIZE}`,
    );
  });

  test('a single short page makes one request', async () => {
    fetchMock.mockResolvedValueOnce(respond(rows(2, 'a')));

    expect(await listRegistrations()).toHaveLength(2);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  test('stops with an error when a later page repeats the first page', async () => {
    fetchMock.mockImplementation(() => Promise.resolve(respond(rows(REGISTRATIONS_PAGE_SIZE, 'a'))));

    await expect(listRegistrations()).rejects.toThrow(/did not advance/);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  test('stops after the page cap even when every page looks new', async () => {
    let n = 0;
    fetchMock.mockImplementation(() => Promise.resolve(respond(rows(REGISTRATIONS_PAGE_SIZE, `p${n++}-`))));

    await expect(listRegistrations()).rejects.toThrow(/exceeded/);
    expect(fetchMock).toHaveBeenCalledTimes(REGISTRATIONS_MAX_PAGES);
  });
});
