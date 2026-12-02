import { beforeEach, describe, expect, it, vi } from "vitest";
import type { DanmakuMessage } from "@/api/types";

const { on } = vi.hoisted(() => ({
  on: vi.fn((_name: string, _listener: (ev: { data: unknown }) => void) => vi.fn()),
}));

vi.mock("@wailsio/runtime", () => ({
  Events: { On: on },
}));

import { createDanmakuSubscription } from "./danmakuSubscription";

function makeMessage(): DanmakuMessage {
  return {
    id: "1",
    nickname: "tester",
    content: "hi",
    level: 1,
    kind: "chat",
    at: 1,
  };
}

describe("createDanmakuSubscription", () => {
  beforeEach(() => {
    on.mockClear();
  });

  it("does not stop until start resolves, then stops exactly once with its handle", async () => {
    let resolveStart!: (handle: string) => void;
    const start = vi.fn(
      () =>
        new Promise<string>((resolve) => {
          resolveStart = resolve;
        }),
    );
    const stop = vi.fn(async () => {});

    const unsubscribe = createDanmakuSubscription("1001", start, stop, () => {});
    unsubscribe();

    expect(start).toHaveBeenCalledWith("1001");
    expect(stop).not.toHaveBeenCalled();

    resolveStart("gen-7");
    await vi.waitFor(() => expect(stop).toHaveBeenCalledTimes(1));
    expect(stop).toHaveBeenCalledWith("gen-7");

    // 重复 unsubscribe 不应重复 stop
    unsubscribe();
    await Promise.resolve();
    expect(stop).toHaveBeenCalledTimes(1);
  });

  it("keeps the generation handle for a normal stop after start", async () => {
    const start = vi.fn(async () => "gen-8");
    const stop = vi.fn(async () => {});
    const received: DanmakuMessage[] = [];

    const unsubscribe = createDanmakuSubscription("2002", start, stop, (msg) => {
      received.push(msg);
    });

    await vi.waitFor(() => expect(on).toHaveBeenCalledTimes(1));
    const listener = on.mock.calls[0]?.[1] as (ev: { data: unknown }) => void;
    listener({ data: { roomId: "other", message: makeMessage() } });
    listener({ data: { roomId: "2002", message: makeMessage() } });
    expect(received).toHaveLength(1);

    unsubscribe();
    await vi.waitFor(() => expect(stop).toHaveBeenCalledWith("gen-8"));
    expect(stop).toHaveBeenCalledTimes(1);
  });
});
