import { expect, test } from "vitest"

import { grammarOf } from "./highlight"
import { languageOf } from "./script"

test("a command is in the language of the program that its first line names", () => {
  for (const [command, language] of [
    ["ls | wc -l", "sh"],
    ["echo '#!python3'", "sh"],
    ["#!python3\nprint(1)", "py"],
    ["\n#!/usr/bin/env python3.12\r\nprint(1)", "py"],
    ["#!/usr/bin/env -S uv run --script\nprint(1)", "py"],
    ["#!/bin/bash -e\nls", "sh"],
    ["#!npx tsx\nlet a: number", "ts"],
    ["#!perl -w\nprint 1", undefined],
  ] as const) {
    expect(languageOf(command), command).toBe(language)
    expect(!!grammarOf(language ?? ""), command).toBe(!!language)
  }
})
