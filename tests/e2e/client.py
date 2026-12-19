"""Launched by the Go harness with its isolated loopback gateway."""
import os
import openai

url = os.environ["LLMR_TEST_URL"]
assert url.startswith("http://127.0.0.1:")
client = openai.OpenAI(base_url=url, api_key=os.environ["LLMR_TEST_KEY"], max_retries=0, timeout=5)
assert [m.id for m in client.models.list()] == ["auto"]
if os.environ.get("LLMR_TEST_RESPONSES") == "1":
    native = dict(model="auto", input="hello", store=False)
    assert client.responses.create(**native).output_text == "Native reply"
    events = list(client.responses.create(**native, stream=True))
    assert events[-1].type == "response.completed"
    assert "".join(e.delta for e in events if e.type == "response.output_text.delta") == "Native reply"
    print("Python Responses passed")
    raise SystemExit(0)
args = dict(model="auto", messages=[{"role": "user", "content": "hello"}])
reply = client.chat.completions.create(**args)
assert reply.choices[0].message.content == "Local reply" and reply.usage.total_tokens == 14
events = client.chat.completions.create(**args, stream=True, stream_options={"include_usage": True})
assert "".join(c.delta.content or "" for e in events for c in e.choices) == "Local reply"
print("OpenAI Python", openai.__version__, "passed")
