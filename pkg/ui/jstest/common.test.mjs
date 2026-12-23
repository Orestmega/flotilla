import test from "node:test";
import assert from "node:assert/strict";
import { inLang } from "./i18n-setup.mjs";
import { auditSearchText, describeSchedule } from "../static/js/views/common.js";
import { fold } from "../static/js/i18n-events.js";

test("schedules are described in words", () => {
  const cases = [
    ["* * * * *", "щохвилини", "every minute"],
    ["*/1 * * * *", "щохвилини", "every minute"],
    ["*/5 * * * *", "кожні 5 хвилин", "every 5 minutes"],
    ["*/2 * * * *", "кожні 2 хвилини", "every 2 minutes"],
    ["0 * * * *", "щогодини", "every hour"],
    ["15 * * * *", "щогодини на 15-й хвилині", "every hour at minute 15"],
    ["0 */1 * * *", "щогодини", "every hour"],
    ["0 */6 * * *", "кожні 6 годин", "every 6 hours"],
    ["0 3 * * *", "щодня о 03:00", "every day at 03:00"],
    ["30 9 * * 1-5", "у будні о 09:30", "on weekdays at 09:30"],
    ["0 9 * * 1", "щопонеділка о 09:00", "every Monday at 09:00"],
    ["0 9 * * 5", "щоп'ятниці о 09:00", "every Friday at 09:00"],
    ["0 0 1 * *", "1-го числа щомісяця о 00:00", "on day 1 of every month at 00:00"],
    ["@daily", "щодня опівночі", "every day at midnight"],
    ["@every 1m", "щохвилини", "every minute"],
    ["@every 1h30m", "раз на 1 год 30 хв", "every 1 h 30 min"],
  ];
  for (const [cron, uk, en] of cases) {
    inLang("uk", () => assert.equal(describeSchedule(cron), uk));
    inLang("en", () => assert.equal(describeSchedule(cron), en));
  }
});

test("a schedule that has no simple description is shown as it is", () => {
  for (const cron of ["0 9 * * 1,3", "0 9 1 * 1", "75 * * * *", "0 25 * * *", "0 9 * * 7", "0 0 0 * *", "0 0 1 6 *", "daily", ""]) {
    assert.equal(describeSchedule(cron), cron);
  }
  assert.equal(describeSchedule(undefined), "");
});

test("the search finds people's actions by the shown words and by the server's", () => {
  const entry = { user: "anna", userKind: "User", action: "scale", resource: "deployments", name: "web", project: "shop", detail: "replicas: 2 → 3", allowed: true, code: 200 };
  inLang("uk", () => {
    const text = auditSearchText(entry);
    for (const query of ["Anna", "масштабування", "застосунок", "web", "shop", "екземпляри: 2 → 3", "replicas", "scale", "deployments"]) {
      assert.ok(text.includes(fold(query)), query);
    }
    assert.ok(!text.includes(fold("заборонено")));
    assert.ok(auditSearchText({ ...entry, allowed: false, code: 403 }).includes(fold("заборонено")));
    assert.ok(auditSearchText({ action: "login", resource: "session", allowed: true, code: 401 }).includes(fold("Невдалий вхід")));
  });
});
