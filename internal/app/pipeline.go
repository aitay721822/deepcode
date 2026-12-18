package app

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"deepcode/internal/knowledge/wiki"
	"deepcode/internal/platform/ai"
	"deepcode/internal/platform/ai/usage"
	"deepcode/internal/platform/events"
	"deepcode/internal/platform/jobs"
	"deepcode/internal/repo/catalog"
	"deepcode/internal/repo/git"
	"deepcode/internal/repo/index/graph"
	"deepcode/internal/repo/index/indexer"
)

// pipeline is the background workflow, driven by events:
//
//	poll (every syncEvery) → index job queued for a moved HEAD
//	job.queued (index)     → indexer.Run → snapshot.published
//	job.queued (reindex)   → indexer.Rebuild → snapshot.published (wiki planned anew)
//	snapshot.published     → wiki job queued → job.queued (wiki) → wiki.Run
//
// Every step's state is in SQLite first; the events only say "go".
type pipeline struct {
	queue     *jobs.Queue
	indexer   *indexer.Indexer
	wiki      *wiki.Generator // nil when no chat model is configured
	catalog   *catalog.Catalog
	syncEvery time.Duration // 0: no polling
	locks     *repoLocks    // serializes startup graph linking with repository jobs
	onLink    func(ctx context.Context, snap int64, link func() (bool, error)) (bool, error)
}

// handlers runs each job kind, the model's tokens counted for the job's
// repository.
func (p pipeline) handlers() map[string]jobs.Handler {
	return map[string]jobs.Handler{
		jobs.KindIndex: p.withRepoLock(func(ctx context.Context, job jobs.Job, progress jobs.Progress) error {
			return retried(p.indexer.Run(usage.WithRepository(ctx, job.RepoID), job.RepoID, job.CommitSHA, progress))
		}),
		jobs.KindReindex: p.withRepoLock(func(ctx context.Context, job jobs.Job, progress jobs.Progress) error {
			return retried(p.indexer.Rebuild(usage.WithRepository(ctx, job.RepoID), job.RepoID, job.CommitSHA, progress))
		}),
		jobs.KindWiki: func(ctx context.Context, job jobs.Job, progress jobs.Progress) error {
			if p.wiki == nil {
				return jobs.Permanent(errors.New("no chat model is configured: set DEEPCODE_CHAT_MODEL"))
			}
			return p.withRepoLock(func(ctx context.Context, job jobs.Job, progress jobs.Progress) error {
				return retried(p.wiki.Run(usage.WithRepository(ctx, job.RepoID), job.RepoID, job.CommitSHA, progress))
			})(ctx, job, progress)
		},
	}
}

func (p pipeline) withRepoLock(h jobs.Handler) jobs.Handler {
	return func(ctx context.Context, job jobs.Job, progress jobs.Progress) error {
		unlock, err := p.locks.lock(ctx, job.RepoID)
		if err != nil {
			return err
		}
		defer unlock()
		return h(ctx, job, progress)
	}
}

// retried is err as the queue retries it: a model or git server it could not
// reach is tried again for about a day (jobs.Transient), one that refused the
// key, model, repository or commit not again (jobs.Permanent).
func retried(err error) error {
	switch {
	case errors.Is(err, ai.ErrRefused), errors.Is(err, git.ErrRefused):
		return jobs.Permanent(err)
	case errors.Is(err, ai.ErrUnavailable), errors.Is(err, git.ErrUnavailable):
		return jobs.Transient(err)
	}
	return err
}

// subscribe queues the wiki of every published snapshot. Should the process
// stop before that, Sync queues the missing wiki.
func (p pipeline) subscribe(bus *events.Bus) {
	if p.wiki == nil {
		return
	}
	events.Subscribe(bus, "wiki.on-snapshot-published", events.TopicSnapshotPublished,
		func(ctx context.Context, e events.SnapshotPublished) error {
			_, err := p.queue.EnqueueWiki(ctx, e.RepoID, e.CommitSHA)
			return err
		})
}

// fillTerms splits the identifiers of the chunks an older version stored
// without terms, beside the server: until it is done they are found by their
// content alone, and a stop leaves the rest to the next start.
func (p pipeline) fillTerms(ctx context.Context) {
	n, err := p.indexer.FillTerms(ctx)
	if n > 0 {
		log.Printf("indexer: split the identifiers of %d chunks stored before this version", n)
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("indexer: splitting the identifiers of earlier chunks stopped (the next start goes on): %v", err)
	}
}

// linkStale links by their imports the files of the snapshots an older
// version published, beside the server: until then retrieval, the wiki's
// planning and its diagram go without them, and a stop leaves the rest to
// the next start.
func (p pipeline) linkStale(ctx context.Context) {
	n, err := p.linkStaleSnapshots(ctx)
	if n > 0 {
		log.Printf("indexer: linked the files of %d snapshots by their imports", n)
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("indexer: linking the files of earlier snapshots stopped (the next start goes on): %v", err)
	}
}

func (p pipeline) linkStaleSnapshots(ctx context.Context) (int, error) {
	snaps, err := p.indexer.Graph.Stale(ctx)
	if err != nil {
		return 0, err
	}
	run := func(unlock func(), s graph.StaleSnapshot) (bool, error) {
		defer unlock()
		return p.linkSnapshot(ctx, s)
	}
	linked := 0
	var deferred []graph.StaleSnapshot
	for _, s := range snaps {
		if err := ctx.Err(); err != nil {
			return linked, err
		}
		unlock, ok := p.locks.tryLock(s.RepoID)
		if !ok {
			deferred = append(deferred, s)
			continue
		}
		did, err := run(unlock, s)
		if err != nil {
			return linked, err
		}
		if did {
			linked++
		}
	}
	for _, s := range deferred {
		unlock, err := p.locks.lock(ctx, s.RepoID)
		if err != nil {
			return linked, err
		}
		did, err := run(unlock, s)
		if err != nil {
			return linked, err
		}
		if did {
			linked++
		}
	}
	return linked, nil
}

func (p pipeline) linkSnapshot(ctx context.Context, snap graph.StaleSnapshot) (bool, error) {
	link := func() (bool, error) { return p.indexer.Graph.LinkIfStale(ctx, snap) }
	if p.onLink != nil {
		return p.onLink(ctx, snap.ID, link)
	}
	return link()
}

// repoLocks serializes startup graph linking with queued jobs for the same
// repository so backfill cannot read pre-reindex files and write stale edges
// over a rebuilt graph.
type repoLocks struct {
	mu   sync.Mutex
	busy map[int64]chan struct{}
}

func newRepoLocks() *repoLocks {
	return &repoLocks{busy: map[int64]chan struct{}{}}
}

func (l *repoLocks) tryLock(repoID int64) (func(), bool) {
	if l == nil {
		return func() {}, true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, taken := l.busy[repoID]; taken {
		return nil, false
	}
	done := make(chan struct{})
	l.busy[repoID] = done
	return func() {
		l.mu.Lock()
		delete(l.busy, repoID)
		close(done)
		l.mu.Unlock()
	}, true
}

func (l *repoLocks) lock(ctx context.Context, repoID int64) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l.mu.Lock()
		wait, taken := l.busy[repoID]
		if !taken {
			done := make(chan struct{})
			l.busy[repoID] = done
			l.mu.Unlock()
			return func() {
				l.mu.Lock()
				delete(l.busy, repoID)
				close(done)
				l.mu.Unlock()
			}, nil
		}
		l.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// poll checks every repository's remote HEAD each syncEvery until ctx is
// cancelled, and does nothing when syncEvery is 0.
func (p pipeline) poll(ctx context.Context) {
	if p.syncEvery <= 0 {
		return
	}
	tick := time.NewTicker(p.syncEvery)
	defer tick.Stop()
	failing := map[int64]string{} // the error last logged for each repository
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			p.pollRound(ctx, failing)
		}
	}
}

// pollRound polls every repository once; the next round tries again after a
// failure. An error is logged unless it is the one last logged for its
// repository, so a git server that stays down is logged once, and so is its
// return. A panic is logged instead of stopping the server.
func (p pipeline) pollRound(ctx context.Context, failing map[int64]string) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("poll: panic: %v", v)
		}
	}()
	repos, err := p.catalog.List(ctx, nil)
	if err != nil {
		log.Printf("poll: %v", err)
		return
	}
	for _, r := range repos {
		job, err := p.catalog.Poll(ctx, r.ID)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if failing[r.ID] != err.Error() {
				log.Printf("poll %s/%s: %v", r.Owner, r.Name, err)
			}
			failing[r.ID] = err.Error()
		default:
			if _, ok := failing[r.ID]; ok {
				log.Printf("poll %s/%s: working again", r.Owner, r.Name)
				delete(failing, r.ID)
			}
			if job != nil {
				log.Printf("poll %s/%s: indexing the new commit %.7s", r.Owner, r.Name, job.CommitSHA)
			}
		}
	}
}
