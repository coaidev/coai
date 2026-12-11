import assert from "node:assert/strict";
import { test } from "node:test";
import { isDefaultRootPassword } from "./default-root-password.ts";

test("recognizes the documented default root credentials", () => {
  assert.equal(isDefaultRootPassword("root", "chatnio123456"), true);
  assert.equal(isDefaultRootPassword(" root ", " chatnio123456 "), true);
});

test("does not flag a changed password or another account", () => {
  assert.equal(isDefaultRootPassword("root", "coai123456"), false);
  assert.equal(isDefaultRootPassword("member", "chatnio123456"), false);
});

test("does not flag empty credentials", () => {
  assert.equal(isDefaultRootPassword("", ""), false);
});
