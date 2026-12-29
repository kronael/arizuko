# Aspect: tests

A candidate adds a test that catches a real regression in code no test
exercises today: an error path, a boundary, a branch the coverage report shows
red.

- **Evidence:** use the project's coverage report. Rank uncovered paths
  by consequence, such as a money calculation, permission check or write.
- **Number:** the mutation the new test kills: change one operator or
  condition in the subject, the test fails; undo it, the test passes.
- **Bar:** at least one killed mutation on code that had no failing test for
  it before.
- ALWAYS test through the public surface the callers use, with real
  dependencies where the repo's tests already use them.
- NEVER derive the expected value from the code under test, and NEVER add a
  test that only raises the coverage number without a killed mutation.
