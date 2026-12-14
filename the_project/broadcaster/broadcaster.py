import asyncio
import json
import os
import urllib.error
import urllib.request

import nats


NATS_URL = os.getenv("NATS_URL", "nats://my-nats.nats.svc.cluster.local:4222")
NATS_SUBJECT = os.getenv("NATS_SUBJECT", "todos")
TARGET_URL = os.getenv("TARGET_URL", "")


def post_todo(todo_text: str) -> None:
    payload_str = json.dumps({"todo": todo_text})
    req = urllib.request.Request(
        TARGET_URL,
        data=payload_str.encode("utf-8"),
        headers={"Content-Type": "application/json"},
    )
    try:
        urllib.request.urlopen(req, timeout=10).close()
    except Exception:
        pass
    print(
        f"Received: {todo_text!r} | Sent to: {TARGET_URL} | Payload: {payload_str}",
        flush=True,
    )

async def main() -> None:
    if not TARGET_URL:
        raise RuntimeError("TARGET_URL environment variable is required")

    nc = await nats.connect(NATS_URL)
    print(f"Connected to {NATS_URL}, subscribing to '{NATS_SUBJECT}'", flush=True)

    async def message_handler(msg) -> None:
        todo_text = msg.data.decode("utf-8")
        try:
            await asyncio.to_thread(post_todo, todo_text)
        except urllib.error.URLError as exc:
            print(f"Failed to POST to {TARGET_URL}: {exc}", flush=True)

    await nc.subscribe(NATS_SUBJECT, cb=message_handler)

    try:
        while True:
            await asyncio.sleep(3600)
    finally:
        await nc.drain()


if __name__ == "__main__":
    asyncio.run(main())