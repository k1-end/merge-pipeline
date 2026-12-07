# Inline review comments

1. A queued review captures an immutable provider snapshot of the diff and its revision. GitHub verifies the pull request has not moved during the paginated file fetch; GitLab uses the diff's base, start, and head SHAs.
2. Staff can queue publication from the review or merge request detail page. A project can also opt in to posting findings from successful reviews. The publication job rechecks the project setting when it runs.
3. Go marks each finding with `<!-- merge-pipeline: NAMESPACE:review-comment:ID -->`, using the installation UUID persisted in PostgreSQL. Laravel uses `<!-- merge-pipeline: review-comment:ID -->`. A retry searches for its exact marker before creating another comment. If the snapshot no longer matches, existing comments can still be recovered, but no new comments are posted from it.
4. The line is resolved against complete unified-diff hunks. When the finding omits a usable location, publication chooses a valid line, preferring the affected file, and labels the comment as a file-level finding. If no text line is available, publication is blocked rather than posting a general comment.
5. GitHub is given the pinned head commit and the `LEFT` or `RIGHT` side. GitLab is given the pinned revision's complete `position` data. The review detail shows the resulting publication status, error, and selected anchor.

Go queues automatic publication in the same transaction as the review result. The persistent write fence controls both manual and automatic publication. Resolution updates the finding in PostgreSQL and does not resolve the upstream thread.
