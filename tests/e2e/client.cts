// Run with Node 24's built-in TypeScript support through the Go harness.
const assert = require("node:assert/strict");
const { OpenAI } = require("openai");

async function main() {
  const baseURL: string = process.env.LLMR_TEST_URL!;
  assert(baseURL.startsWith("http://127.0.0.1:"));
  const client = new OpenAI({baseURL, apiKey: process.env.LLMR_TEST_KEY, maxRetries: 0, timeout: 5000});
  const models = await client.models.list();
  assert.deepEqual(models.data.map((m: {id:string}) => m.id), ["auto"]);
  if (process.env.LLMR_TEST_RESPONSES === "1") {
    const native = {model:"auto",input:"hello",store:false};
    assert.equal((await client.responses.create(native)).output_text, "Native reply");
    const events = await client.responses.create({...native,stream:true});
    let content = "", last = "";
    for await (const event of events) {
      if (event.type === "response.output_text.delta") content += event.delta;
      last = event.type;
    }
    assert.equal(last, "response.completed");
    assert.equal(content, "Native reply");
    console.log("Node Responses passed");
    return;
  }
  const args = {model:"auto", messages:[{role:"user",content:"hello"}]};
  const reply = await client.chat.completions.create(args);
  assert.equal(reply.choices[0].message.content, "Local reply");
  assert.equal(reply.usage.total_tokens, 14);
  const stream = await client.chat.completions.create({...args,stream:true,stream_options:{include_usage:true}});
  let text = "";
  for await (const chunk of stream) text += chunk.choices[0]?.delta?.content ?? "";
  assert.equal(text,"Local reply");
  console.log("OpenAI Node SDK passed");
}
main().catch(e=>{ console.error(e.message); process.exitCode=1; });
