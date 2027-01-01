# Statistics/History Store: 로그·메트릭 전용 저장소 계층 설계안

> 상태: 제안(Proposed) — 아직 결정되지 않음, 리뷰 대기
> 작성일: 2026-08-27
> 관련 문서: [federated-piper.md](federated-piper.md) (실행 소유권 모델),
> `docs/adversarial-qa-2026-08-25.md` §R (현황 조사),
> `docs/frontend/develop.md` (프론트엔드 컨벤션, §8에서 참조)

## 0. 목적

이 설계가 풀려는 문제는 하나다.

> **파이프라인 Run 로그와 ML 메트릭(`run_metrics`)이 프로젝트/크리덴셜 같은
> OLTP 메타데이터와 같은 관계형 DB, 같은 커넥션 풀에 쌓이고 있고, 백엔드를
> Elasticsearch/ClickHouse/Loki/InfluxDB 같은 통계·시계열 전용 저장소로
> 바꿀 방법이 없다.**

`internal/logstore/logstore.go`의 인터페이스(`LogStore`/`MetricStore`)는
"어떤 백엔드로도 교체 가능하게" 설계 의도를 갖고 있었지만, 실제 구현체는
`sqlite.go`/`postgres.go` 둘뿐이고 그마저 `server.db.driver`에 종속돼
있어 독립적으로 고를 수 없다. 이 설계안은 그 갭을 메운다.

**이 문서가 다루지 않는 것**: `notebook_history`, `service_history`,
`pipeline_template_versions`의 **백엔드 교체**(ES/ClickHouse로 옮기는 것)는
범위에서 제외한다 (§1 참고) — 이 셋을 "기록"의 범주에서 빼는 게 아니라,
이미 잘 기록되고 있고 볼륨이 작아 관계형 DB로 충분하다는 뜻이다.
Home-Member 실행 모델이나 Runtime 선택([federated-piper.md](federated-piper.md))도
건드리지 않는다 — Member 하나가 자신의 로그/메트릭 백엔드를 소유하는 것은
federated 모델의 "Storage는 해당 Piper가 소유하는 resource"(§7) 원칙과
호환된다.

## 1. 범위: Control/State 데이터 vs History 데이터

먼저 이 시스템의 데이터를 성격에 따라 두 범주로 나눠야 한다. 이 구분이
이 설계 전체의 전제다.

- **Control/State 데이터** — "지금 상태가 무엇인가"를 나타낸다. 덮어써도
  되고, 소유자(run, notebook, service)가 사라지면 같이 사라져도 된다.
  예: `runs`/`steps`의 현재 status, `notebook_servers`/`services`의
  현재 endpoint·pid·상태. 이건 이 설계의 대상이 아니다 — 지금처럼
  OLTP DB가 계속 소유한다.
- **History 데이터** — "무엇이 있었는가"를 나타낸다. 정의상 append-only고,
  Control/State 레코드가 지워지거나 덮어써져도 **독립적으로 남아야 한다.**
  볼륨의 크고 작음은 이 범주 판정과 무관하다 — `notebook_history` 한 줄도,
  `logs` 백만 줄도 똑같이 History다.

| 데이터 | 범주 | 볼륨 | 쓰기 패턴 | 현재 상태 | 백엔드 교체 필요? |
|---|---|---|---|---|---|
| `runs`/`steps`의 status 필드 | Control/State | - | 덮어쓰기 | 정상 (이 설계 대상 아님) | 해당 없음 |
| `notebook_servers`/`services`의 현재 상태 | Control/State | - | 덮어쓰기 | 정상 (이 설계 대상 아님) | 해당 없음 |
| `logs` (step 로그 라인) | **History** | 큼, run당 수백~수만 줄 | 실행 중 연속 append | append-only, 그런데 OLTP DB에 혼재하고 run 삭제에 종속(§2.1) | **필요** |
| `run_metrics` (key/value 시계열) | **History** | 큼, epoch마다 다수 | 실행 중 연속 append | 위와 동일 | **필요** |
| `notebook_history` | **History** | 작음, lifecycle 전환당 1행 | 드묾 (start/stop/restart/delete) | 이미 append-only, 08-26/27에 신규 확인, run 삭제와 무관하게 독립적으로 잘 동작 | 불필요 |
| `service_history` | **History** | 작음, 배포당 1행 | 드묾 (deploy/restart/delete) | 이미 append-only 확인됨, 독립적으로 잘 동작 | 불필요 |
| `pipeline_template_versions` | **History** | 작음, 템플릿 저장당 1행 | 드묾 (템플릿 수정 시) | 이미 버전 관리됨, 독립적으로 잘 동작 | 불필요 |

이 표에서 중요한 건 아래쪽 세 줄(`notebook_history`/`service_history`/
`pipeline_template_versions`)도 위쪽 두 줄(`logs`/`run_metrics`)과
**같은 History 범주**라는 점이다 — 단지 볼륨이 작아서 관계형 DB
안에서도 이미 "제대로 기록되는" 상태에 도달해 있을 뿐이다. 그래서
이 셋은 §2.1의 append-only 원칙을 **이미 만족**하고 있고(예:
`notebook_history`는 애초에 `runs`처럼 삭제 시 같이 지워지는 FK
CASCADE 구조가 아니라, 삭제 직전 상태를 별도 row로 archive하는
구조), 이 설계 문서가 새로 고쳐야 할 건 `logs`/`run_metrics`
쪽뿐이다 — **"기록 자체가 안 되고 있어서" 빠진 게 아니라 "이미
잘 되고 있어서" 이번 백엔드 교체 작업 목록에서만 빠진 것**이다.
사용자가 말한 "통계성 데이터"(백엔드를 ES/ClickHouse 등으로
바꿔야 할 필요가 있는 데이터)도 이 둘을 가리킨다.

## 2. 핵심 원칙

### 2.1 Append가 본질, 삭제는 본질이 아니다

> **로그/메트릭은 history다. History의 정의상 쓰기만 있고 지우기는
> 없다.** "run을 지웠으니 로그도 지운다"는 지금 코드의 가정이지,
> history 데이터의 자연스러운 수명 주기가 아니다.

현재 `internal/store/store.go:326-345`의 `deleteRunQueries`/
`deleteRunsQueries`는 `DeleteRun`/`DeleteRuns` 호출 시 다음을 한
트랜잭션으로 하드 삭제한다.

```go
DELETE FROM run_metrics WHERE project_id=? AND run_id=?
DELETE FROM logs        WHERE project_id=? AND run_id=?
DELETE FROM steps       WHERE project_id=? AND run_id=?
DELETE FROM runs        WHERE project_id=? AND id=?
```

이 경로는 사용자가 명시적으로 run을 지울 때뿐 아니라
`internal/runlifecycle/retention.go`의 `RunTTL`/`max_runs` 자동
정리에서도 그대로 호출된다 — 즉 지금은 **"OLTP 메타데이터 정리"와
"통계 데이터 정리"가 완전히 같은 트리거, 같은 트랜잭션**에 묶여 있다.

이 설계는 이 결합을 끊는다.

- `runs`/`steps` (OLTP 메타데이터)의 삭제·TTL 정리는 지금처럼
  `RunTTL`/`ArtifactTTL`/`max_runs`가 계속 담당한다 — **이건 바뀌지
  않는다.**
- `logs`/`run_metrics` (statistics)는 **더 이상 `DeleteRun`/
  `DeleteRuns`가 지우지 않는다.** 이 데이터의 보존 기간은 이 설계가
  새로 정의하는 stats store 자신의 retention이 독자적으로 결정한다
  (§5).
- 즉 "run 메타데이터가 사라진 뒤에도 그 run의 로그/메트릭은 stats
  store의 retention 기간 동안 계속 조회 가능"해진다. 이는 회귀가
  아니라 의도된 설계다 — 실제로 Kubeflow(MLMD)와 SageMaker
  (CloudWatch)도 학습 메타데이터와 로그의 수명 주기를 분리해서
  다룬다.

### 2.2 인터페이스에 Delete를 두지 않는다

Append-only를 코드 레벨 계약으로 강제하기 위해, 새 `Backend` 인터페이스
자체에 `Delete`/`Update` 메서드를 두지 않는다 (§4). 삭제가 필요한
예외적 상황(GDPR 요청 등)은 별도의 opt-in `Purger` 인터페이스로
분리하고, 어떤 자동 트리거(run 삭제, TTL)에도 연결하지 않는다 — 사람이
명시적으로 호출해야만 동작한다.

### 2.3 백엔드 교체는 배포 시점 설정이다

`storage.Open(url, token)` (`pkg/storage/helpers.go:116`)이 이미
`s3://`/`gs://`/`azblob://`/`file://`/`http://` 스킴으로 아티팩트
백엔드를 고르는 선례를 갖고 있다. Stats store도 같은 패턴 — URL 스킴
기반 `Open` 함수 하나로 백엔드를 고른다. 단, 로그/메트릭은 시계열
집계·전문 검색처럼 아티팩트 저장소와 다른 질의 방식이 필요하므로
`storage.Store` 인터페이스를 재사용하지 않고 이 도메인 전용 인터페이스를
새로 정의한다 (`docs/adversarial-qa-2026-08-25.md` R-1에서 이미 이
방향을 메모해 둠).

## 3. 패키지 구조

```
pkg/statsstore/                   (새 패키지, storage처럼 embeddable public API)
  statsstore.go                   -- LogLine, MetricPoint, 쿼리 타입, Backend 인터페이스
  open.go                         -- Open(logURL, metricURL string) (LogBackend, MetricBackend, error)
  sqlitebackend/                  -- 기본값: 기존 internal/logstore/sqlite.go 재배치
  postgresbackend/                -- 기본값: 기존 internal/logstore/postgres.go 재배치
  elasticsearch/                  -- 신규
  clickhouse/                     -- 신규
  loki/                           -- 신규 (로그 전용)
  influxdb/                       -- 신규 (메트릭 전용)
```

`internal/logstore`는 당분간 `pkg/statsstore`의 `sqlitebackend`/
`postgresbackend`를 감싸는 얇은 어댑터로 남겨 `internal/store/store.go`
등 기존 호출부를 깨지 않는다 (§6 이행 계획).

## 4. 인터페이스 설계

```go
package statsstore

type LogLine struct {
    ProjectID string
    RunID     string
    StepName  string
    Ts        time.Time
    Stream    string // stdout | stderr
    Line      string
}

type MetricPoint struct {
    ProjectID string
    RunID     string
    StepName  string
    Key       string
    Value     float64
    Ts        time.Time
}

type LogQuery struct {
    ProjectID, RunID, StepName string
    AfterID                    int64     // 기존 증분 폴링 호환
    Since, Until                time.Time // 신규: 시간 범위 질의 (ES/ClickHouse 활용)
}

type MetricQuery struct {
    ProjectID, RunID, StepName string
    Since, Until                time.Time
}

// LogBackend appends and queries step log lines. No Delete method by design —
// see §2.2: retention is the backend's own concern, not an app-triggered mutation.
type LogBackend interface {
    AppendLogs(ctx context.Context, lines []LogLine) error
    QueryLogs(ctx context.Context, q LogQuery) ([]LogLine, error)
    io.Closer
}

// MetricBackend appends and queries run metrics.
type MetricBackend interface {
    AppendMetrics(ctx context.Context, points []MetricPoint) error
    QueryMetrics(ctx context.Context, q MetricQuery) ([]MetricPoint, error)
    io.Closer
}

// Purger is an optional, explicitly-invoked capability for compliance-driven
// hard deletes (e.g. GDPR erasure requests). It is never called by run
// retention, schedule max_runs, or any automatic cleanup path — only by an
// operator-initiated admin action.
type Purger interface {
    PurgeProject(ctx context.Context, projectID string) error
    PurgeRun(ctx context.Context, projectID, runID string) error
}
```

로그와 메트릭을 별도 인터페이스로 나눈 이유: 실제 운영에서 로그는
Loki로, 메트릭은 InfluxDB로 — 이렇게 **각기 다른 전용 백엔드를 따로
붙이는 조합**이 흔하다 (Kubeflow도 정확히 이 조합을 씀, §7). 하나의
`Backend` 인터페이스로 묶으면 이 조합이 불가능해진다.

## 5. 설정과 백엔드 선택

```yaml
stats:
  logs:
    url: "sqlite://"            # 기본값 — 지정 안 하면 현재처럼 메인 DB 사용
    retention: 0                # 0 = 무제한 (기본값, 지금과 동일한 동작)
  metrics:
    url: "clickhouse://ch-host:9000/piper?table=run_metrics"
    retention: 2160h            # 90일 — ClickHouse가 TTL로 직접 관리
```

- `url`이 비어 있으면 `sqlite://` (또는 `server.db.driver`가
  postgres면 그 연결)로 폴백 — **기존 사용자는 아무것도 안 바꿔도
  지금과 동일하게 동작**한다. 이게 중요한 이유는 이 프로젝트가 이미
  breaking-change 없는 마이그레이션을 원칙으로 삼기 때문
  ([federated-piper.md](federated-piper.md) §13.6).
- `retention`은 **stats store 자신의 설정**이지 `RunTTL`의 별칭이
  아니다. ES/ClickHouse/Loki/InfluxDB로 붙이면 이 값은 해당 백엔드의
  네이티브 TTL/ILM 정책을 구성하는 데만 쓰이고, `runs` 테이블 삭제와는
  완전히 무관하게 동작한다.
- `sqlite://`/`postgres://` 기본 백엔드에도 `retention`을 지원한다
  (§5.1) — 관계형 DB는 네이티브 TTL이 없으므로 Piper가 별도의 시간
  기반 sweep을 돌린다. 이 sweep은 `run_id`가 아니라 순수하게
  `ts < now - retention`만 보고 지운다 — **run이 아직 존재하든
  말든 상관없다.**

### 5.1 기본 백엔드의 자체 retention (신규 동작)

```go
// internal/runlifecycle 밖, statsstore 패키지 자체의 백그라운드 sweep.
// RunTTL/ArtifactTTL과 별개 티커로 동작하며 runs/steps 테이블을 전혀 보지 않는다.
func (s *sqliteBackend) sweepExpired(ctx context.Context, retention time.Duration) error {
    cutoff := time.Now().UTC().Add(-retention)
    // DELETE FROM logs WHERE ts < cutoff
    // DELETE FROM run_metrics WHERE ts < cutoff
}
```

이렇게 하면 "run 메타데이터는 30일 후 지우고 싶지만, 로그는 컴플라이언스
때문에 1년 보관해야 한다" 같은 요구도 설정 두 줄로 표현된다 —
지금처럼 하나의 `RunTTL`이 강제로 둘 다 지우는 것보다 유연하다.

## 6. 백엔드별 매핑 메모

| 백엔드 | 로그 | 메트릭 | Retention 메커니즘 |
|---|---|---|---|
| SQLite/Postgres (기본) | `logs` 테이블 그대로 | `run_metrics` 테이블 그대로 | §5.1의 자체 sweep (Piper가 관리) |
| Elasticsearch | index-per-project 또는 per-project-per-month (`piper-logs-{project}-2026.08`), 전문 검색 가능 | 별도 index, 집계 질의 | ILM(Index Lifecycle Management) 정책 — ES가 관리, Piper는 트리거 안 함 |
| ClickHouse | `MergeTree`, `(project_id, run_id, step_name, ts)` 파티션 | 동일 엔진, 컬럼형이라 집계 빠름 | 테이블 `TTL ts + INTERVAL N DAY DELETE` — ClickHouse가 관리 |
| Loki (로그 전용) | label `{project_id, run_id, step_name}` + push API | 미지원 (로그 전용 백엔드) | Loki 자체 retention 설정 |
| InfluxDB (메트릭 전용) | 미지원 | measurement `run_metrics`, tag `project_id/run_id/step_name`, field `value` | 버킷 retention policy |

Loki/InfluxDB는 로그 또는 메트릭 중 하나만 지원하므로, 설정에서
`stats.logs.url`과 `stats.metrics.url`을 독립적으로 지정할 수 있게 한
것(§5)이 여기서 의미가 생긴다 — "로그는 Loki, 메트릭은 그냥 기본
Postgres" 같은 절반 채택도 가능해야 한다.

## 7. Kubeflow/SageMaker 대비 이 설계의 위치

| | Kubeflow | SageMaker | 이 설계 후 Piper |
|---|---|---|---|
| 메타데이터 DB | MLMD (실행 계보) | Training Job API | `runs`/`steps` (OLTP, 그대로) |
| 로그 | 보통 Loki/ES | CloudWatch Logs | `stats.logs.url`로 선택 가능 |
| 메트릭 | Prometheus (인프라) + 자체 실험 메트릭 | CloudWatch Metrics | `stats.metrics.url`로 선택 가능 |
| 메타데이터-통계 결합도 | 분리 | 분리 | **분리** (현재는 결합) |

이 설계가 끝나도 채우지 못하는 갭(별도 이슈로 남김, 이 설계의 범위
아님): 아티팩트 lineage 그래프 부재, `/metrics` Prometheus 엔드포인트가
ML 메트릭을 안 실어 나르는 문제 (`docs/adversarial-qa-2026-08-25.md` §R,
§S).

## 8. 프론트엔드 영향과 설계

`docs/frontend/develop.md` 확인 및 실제 로그/메트릭/히스토리 소비 코드
조사 결과, 백엔드 API 계약(엔드포인트 경로, 응답 shape) 자체는 이
설계로 안 바뀌므로 **기존 sqlite/postgres 배포에서 프론트엔드를 고칠
필요는 없다.** 다만 실제 코드를 보니 이 설계가 그대로 노출시키는
기존 프론트엔드 갭이 세 가지 있고, 외부 백엔드(ES/ClickHouse)를 실제로
붙이면 지금은 거의 안 드러나던 문제가 표면화된다.

### 8.1 로그 스트림: SSE → 폴링으로 전환 (결정)

**결정: run 로그 tailing은 SSE를 버리고 짧은 간격 폴링으로 바꾼다.**
`/events`(프로젝트 전역 이벤트 버스, `serve.go`)는 SSE로 그대로 둔다 —
이 결정은 로그 스트림에만 적용된다.

이유는 세 가지다.

1. **지금도 SSE가 진짜 push가 아니다.** 서버가 500ms 티커로 store를
   폴링해서 그 결과를 SSE로 밀어주는 구조다
   (`pkg/pipeline/run/handler.go:401-454`) — 즉 "SSE라서 폴링 비용이
   없다"는 장점 자체가 애초에 없다. 폴링으로 바꿔도 서버 부하는
   달라지지 않고, 브라우저가 긴 연결 하나 대신 짧은 간격 fetch를
   반복하는 것으로 바뀔 뿐이다.
2. **현재 SSE 경로에 실제 버그가 있다.** 서버가 store 질의 실패 시
   보내는 named `error` 이벤트(`handler.go:428-431`,
   `event: error\ndata: <msg>`)를 `useRunLogs`
   (`frontend/src/features/runs/hooks.ts:140-164`)가 전혀 듣지 않는다
   — `error` 리스너가 없어서 이 프레임은 무시되고, 이어서 스트림이
   끊기면 `es.onerror`(transport 레벨)가 `done=true`로 처리한다. 즉
   **"log store 장애"와 "run이 끝나서 스트림이 정상 종료"가 화면에서
   구분이 안 된다.** 지금 sqlite/postgres 구성에서는 이 경로가 거의 안
   타지만, ES/ClickHouse를 붙이면 "run은 멀쩡한데 로그 백엔드만
   죽는" 게 실제 1급 장애 모드가 된다.
3. **폴링으로 바꾸면 이 버그를 새로 고치는 대신 아예 없앨 수 있다.**
   React Query의 `refetchInterval`(`docs/frontend/develop.md`의
   폴링 컨벤션, `backgroundPolling()`)로 옮기면 store 질의 실패가
   그냥 `query.isError`로 잡히고, 이미 프로젝트 전체가 쓰는
   `QueryErrorNotice`(§8.5) 표준 경로를 그대로 재사용한다 — SSE
   전용 에러 처리를 새로 설계할 필요가 없어진다.

구현 방향: 이미 죽어 있던 `GET /runs/:id/steps/:step/logs`
(`getRunLogs`, `frontend/src/features/runs/api.ts:73-84`)를 살린다.
쿼리 파라미터가 `after_id`로 나가는데 서버는 `after`로 읽는
불일치(`handler.go:392`)를 이번에 고치고, `useRunLogs`를 raw
`EventSource` 훅에서 `after` 커서를 유지하는 일반 `useQuery` +
`refetchInterval`(1~2초) 훅으로 다시 짠다. `logs/stream` SSE
엔드포인트와 `internal/event` 기반 배선은 제거 대상 — 트레이드오프는
지연시간이 500ms에서 1~2초로 늘어나는 정도다.

### 8.1.1 검토: `/events`를 Centrifuge(Go 라이브러리)로 교체할까 — 채택 안 함

[Centrifuge](https://github.com/centrifugal/centrifuge)는 Centrifugo
서버가 내부적으로 쓰는 임베더블 Go 라이브러리다(별도 프로세스로 띄우는
Centrifugo 자체가 아니라 라이브러리로 붙이는 경우를 말하는 것으로
이해했다). 처음 이 라이브러리를 기각한 근거("핵심 가치가
Redis/Nats로 여러 replica의 pub/sub을 동기화하는 것"이라 Piper의
단일 replica 모델과 안 맞는다)는 **정확하지 않았다** — Centrifuge는
`MemoryEngine`으로 Redis 없이 단일 노드에서도 돌아가고, 재연결 시
놓친 메시지를 복구하는 recovery 메커니즘도 단일 노드 모드에서 그대로
쓸 수 있다(다만 프로세스가 재시작되면 in-memory 버퍼는 같이 날아간다).
그래서 "여러 replica냐 아니냐"는 이 결정의 진짜 근거가 아니다.

**교체 장단점 (올바른 기준으로 다시)**

| | 장점 | 단점 |
|---|---|---|
| 재연결/복구 | 재연결 시 놓친 이벤트를 recovery 버퍼로 복구 — 지금 `internal/event.Hub`는 "느린 구독자는 그냥 드롭"(`event.go:32-34` 주석)이라 이게 전혀 없음 | 프로세스 재시작 시엔 Redis 없이는 여전히 유실(단일 노드 한계) |
| 코드/의존성 | Channel/presence/keep-alive/ping 같은 실시간 transport 관례를 직접 안 짜도 됨, 검증된 라이브러리 | 새 의존성 + 인증·채널 네이밍 통합 작업, 지금 103줄 Hub 대비 확실히 무거워짐 |
| 확장성 | 나중에 WebSocket이나 여러 실시간 기능(알림, 서빙/노트북 상태 push)이 늘어나면 하나의 transport로 통일 가능 | 지금은 그런 기능이 없음 — 필요해질지 모르는 것에 미리 투자 |

**그런데 이 표 자체가 지금 상황에 안 맞는 질문이다.** 실제로 코드를
더 파보니, 이 장단점을 따질 필요조차 없는 사실이 나왔다:

> **`/events`를 구독하는 곳이 프론트엔드에도, Home-Member federation
> relay에도 전혀 없다.** `frontend/src/features/runs/api.ts:117-119`의
> `eventsStreamURL()`은 정의만 돼 있고 호출하는 곳이 코드베이스
> 전체에 없다 — grep으로 프론트엔드 전체를 뒤져도 `/events`에 대해
> `new EventSource(...)`를 여는 컴포넌트가 하나도 없다(로그 스트림
> 쪽 `EventSource` 하나가 유일하고, 그건 §8.1 결정으로 폴링으로
> 옮긴다). `internal/queue`, `pkg/serving`, `pkg/notebook`이
> `events.Publish(...)`를 계속 호출해서 이벤트를 만들고는 있지만
> (`events.go:10-12`, `internal/queue/queue.go:951-953`,
> `pkg/serving/manager.go:188`, `pkg/notebook/manager.go:463` 등),
> 이걸 실제로 받아서 화면에 쓰는 소비자가 지금 하나도 없다 —
> `serve.go:631` `eventsHandler`도 라우트만 등록돼 있을 뿐이다.

즉 지금은 **"신뢰성 있는 실시간 채널이 필요한가"를 물을 단계가
아니라 "이 채널을 아무도 안 쓰고 있다"**는 게 먼저 확인해야 할
사실이었다. 소비자가 없는 스트림의 transport를 더 견고하게
만드는 건 장단점을 아무리 정확히 따져도 지금 시점에는 투자 대비
가치가 0이다 — 프로젝트 전체가 이미 지키고 있는 원칙("가상의 미래
요구를 위해 설계하지 않는다")과 정확히 충돌하는 선택이 된다.

**결정: 지금은 교체하지 않는다.** 근거를 replica 수(틀렸던 근거)에서
"실제 소비자 부재"(맞는 근거)로 바꾼다.

**재검토 조건** (기존 "수평 확장이 필요해지면"을 아래로 교체·보강):
1. `/events`/`eventsStreamURL()`을 실제로 구독하는 프론트엔드 기능
   (예: 알림 벨, run 상태 실시간 토스트)이 생기는 시점 — 그때가 돼야
   재연결 유실이 실제 사용자 체감 문제인지 판단할 수 있다.
2. 그 기능이 실제로 생겼는데 재연결 시 이벤트 유실이 눈에 띄는
   문제로 보고되는 시점.

이와 별개로, `/events`가 의도된 미래 기능을 위한 스캐폴딩인지 아니면
정리가 안 된 죽은 코드인지는 이 문서 범위 밖의 별도 확인이 필요하다
(§10 열린 질문에 추가).

### 8.2 Capability 확산 — 새로 만들 필요 없이 기존 패턴을 확장한다

이미 정확히 맞는 선례가 있다: `GET /api/capabilities`
(`routes_access.go:20-30`)가 인증/로그인 관련 플래그를 한 번 내려주고,
프론트는 앱 부트스트랩 시 한 번 fetch해서 `AuthProvider`/`useAuth()`
컨텍스트로 전역 공급한다 (`frontend/src/features/auth/context.tsx:29-52`).
`LoginPage.tsx`가 `capabilities.login_mode`로 폼을 통째로 갈아 끼우는
것과 같은 방식으로, 이 응답에 `logs_backend`/`metrics_backend`
(예: `"clickhouse"`, `"sqlite"`) 같은 필드를 추가하면 된다.

이게 필요한 이유: 백엔드마다 실제 지원 기능이 다르다 — ES는 서버사이드
전문 검색이 가능하지만 sqlite 기본 구현은 안 된다. 지금 `LogViewer.tsx`는
전체 라인을 메모리에 올려두고 클라이언트 사이드로만 검색하는데
(§8.3 참고), capability로 "서버사이드 검색 가능" 여부를 알면 그때
가서 UI를 분기할 수 있다. 지금 당장 새 검색 UI를 만들 필요는 없고,
백엔드가 이 정보를 노출할 수 있는 구조만 §9 Phase 1에 끼워 넣으면
된다.

### 8.3 로그/메트릭 조회는 지금 "전량 무제한 fetch" 가정이다 — 백엔드 교체 시 위험 신호

- **로그**: `LogViewer.tsx`가 받은 라인을 전부 단일 `useState` 배열에
  쌓고 DOM에 그대로 매핑한다 — 캡도, 가상 스크롤도, 서버사이드 검색도
  없다. Step 단위 스트림이라 지금은 볼륨이 자연히 제한되지만, ES처럼
  대량의 과거 로그를 한 번에 돌려줄 수 있는 백엔드를 붙였을 때도 이
  가정이 안전한지는 별도로 점검이 필요하다.
- **메트릭이 더 심각하다**: `ExperimentDetailPanel.tsx`가 실험의 run
  N개에 대해 `useQueries`로 **run당 개별 GET 요청**을 병렬로
  날리고(`frontend/src/features/runs/components/ExperimentDetailPanel.tsx:34-39`),
  배치 엔드포인트도, 시간 범위 필터도, 페이지네이션도 없다. 이 설계
  §4가 `MetricQuery`에 추가한 `Since`/`Until`을 실제로 활용하려면
  프론트가 그 필드를 넘길 수 있어야 하는데, 지금 `getRunMetrics`
  (`frontend/src/features/runs/api.ts:112-114`)는 파라미터가 아예
  없다 — 이건 이번 백엔드 설계와 별개로 언젠가 손볼 스케일링 문제로
  남겨두되(§10 열린 질문에 추가), 최소한 §9 Phase 1에서 `MetricQuery`를
  구현할 때 향후 이 필드들을 프론트가 채울 수 있게 API 시그니처만
  열어둔다.

### 8.4 참고할 기존 좋은 패턴 — notebook/service 히스토리

반대로 `notebook_history`/`service_history` 목록 UI
(`NotebookHistoryPage.tsx`, `ServingHistoryPage.tsx`)는 이미
`X-Total-Count` 헤더 + `getWithTotal` + `DataGridPaginationBar`
서버사이드 페이지네이션 패턴(`docs/frontend/develop.md` "Pagination"
절)을 제대로 따르고 있다. 로그/메트릭 쪽에 나중에 페이지네이션을
추가한다면 이 두 페이지가 그대로 참고 구현이다 — 새 패턴을 발명할
필요가 없다.

### 8.5 `QueryErrorNotice`의 "백엔드 다운" 배너는 별도 sentinel error가 필요

`QueryErrorNotice.tsx`의 `isMemberUnavailable()`은 `ApiError.status===503`
+ 메시지에 `"member unavailable"` 포함 여부만 보는 순수 클라이언트
패턴 매치이고, 서버는 `memberclient.ErrMemberUnavailable`
(`internal/memberclient/client.go:28`)을 `errors.Is`로 판별해 503으로
매핑한다(`pkg/pipeline/run/handler.go:78-87`의 `writeMemberError`).
"로그/메트릭 백엔드만 다운, run 자체는 멀쩡" 상황에 같은 톤의 배너를
띄우려면:

1. `pkg/statsstore`에 `ErrBackendUnavailable` 같은 sentinel error를
   정의하고, 핸들러가 `errors.Is`로 판별해 503 + 구분되는 메시지
   문자열로 매핑한다.
2. `QueryErrorNotice.tsx`에 `isMemberUnavailable`과 나란히
   `isStatsBackendUnavailable` 분기와 그에 맞는 문구를 추가한다 (지금
   컴포넌트는 "특수 케이스 인식"과 "하드코딩된 문구 하나"가 묶여
   있어서, 케이스가 늘면 문구 분기도 같이 늘어야 한다).
3. 단, 이 배너 패턴은 React Query의 `isError`/`error`를 전제로 하는데
   `useRunLogs`는 React Query 훅이 아니라 raw `EventSource` 훅이다
   (§8.1) — 스트리밍 로그 쪽은 이 배너 패턴을 그대로 재사용할 수 없고,
   SSE `error` 프레임을 별도로 상태화해서 유사한 배너를 직접 그려야
   한다.

이 항목은 §9 Phase 2(외부 백엔드 구현)에서 실제 장애를 재현 가능하게
만들 때 같이 처리한다 — Phase 1(sqlite/postgres 재배치)만으로는 이
장애 모드 자체가 아직 발생하지 않으므로 급하지 않다.

## 9. 이행 계획

Breaking change 없이 단계적으로 이행한다.

**Phase 0 — retention 분리 (인터페이스 변경 없음)**
- `deleteRunQueries`/`deleteRunsQueries`에서 `DELETE FROM run_metrics`,
  `DELETE FROM logs` 두 줄을 제거한다.
- `internal/logstore`에 §5.1의 독립적인 시간 기반 sweep을 추가하고,
  기본값(`retention: 0`)은 무제한 — 즉 **아무 설정도 안 바꾼 기존
  사용자는 동작이 그대로**다 (로그/메트릭이 이전보다 오래 남을 뿐, 이건
  사용자가 원한 방향).
- 이 단계만으로 "run을 지웠는데 로그가 같이 사라지는" 문제가 해결된다.

**Phase 1 — 인터페이스 도입, 기본 백엔드 재배치**
- `pkg/statsstore`에 §4 인터페이스 정의.
- `internal/logstore/sqlite.go`/`postgres.go`를
  `pkg/statsstore/sqlitebackend`/`postgresbackend`로 이동, `internal/logstore`는
  하위 호환 어댑터로 축소.
- `Open(logURL, metricURL)` 구현, 빈 값이면 기존 `server.db.driver` 기반
  동작으로 폴백.
- `internal/store/store.go`의 `buildRepos()`가 `stats.logs.url`/
  `stats.metrics.url` 설정을 읽어 `Repos.Log`/`Repos.Metric`을 채우도록
  변경.
- (프론트엔드, §8.1) 로그 tailing을 SSE에서 폴링으로 전환한다:
  `getRunLogs`의 `after_id`/`after` 파라미터 불일치를 고치고,
  `useRunLogs`를 `refetchInterval` 기반 `useQuery`로 재작성, `logs/stream`
  SSE 엔드포인트와 관련 배선을 제거한다.
- (프론트엔드, §8.3) `MetricQuery`에 `Since`/`Until`을 추가할 때
  `getRunMetrics` API 시그니처도 같이 확장해 향후 프론트가 채울 수
  있게 열어둔다 (지금 당장 UI를 만들 필요는 없음).

**Phase 2 — 외부 백엔드 구현**
- Elasticsearch, ClickHouse 어댑터 추가 (우선순위: 사용자 요청 기준으로
  정함). 각각 contract test(§4 인터페이스에 대한 공통 테스트 스위트)로
  기존 sqlite/postgres 구현과 동일하게 검증.
- (프론트엔드, §8.2/§8.5) `GET /api/capabilities`에 `logs_backend`/
  `metrics_backend` 필드 추가. `pkg/statsstore`에
  `ErrBackendUnavailable` sentinel 추가하고 `QueryErrorNotice.tsx`에
  대응하는 배너 분기 추가 — 이 시점에야 "백엔드만 다운" 장애가 실제로
  발생 가능해지므로 여기서 처리한다.

**Phase 3 — Loki/InfluxDB (선택)**
- 로그 전용/메트릭 전용 백엔드. 수요 확인 후 진행.

## 10. 열린 질문 (사용자 결정 필요)

1. **삭제된 run의 로그/메트릭을 API로 계속 조회 가능하게 둘 것인가?**
   현재 `getLogs`/`getMetrics` 핸들러(`pkg/pipeline/run/handler.go:383`,
   `:498` 부근)는 `runs` 테이블 존재 여부를 확인하지 않고 곧바로
   logstore를 질의한다 — 즉 이 설계를 적용하면 **run 메타데이터가
   사라진 뒤에도 로그/메트릭 API가 그대로 응답한다.** 이걸 의도된
   동작으로 확정할지, 아니면 "run이 없으면 404" 체크를 추가해서 UI
   상에서는 안 보이지만 데이터는 보존되는 형태로 갈지 결정이 필요하다.
2. **ES/ClickHouse 중 우선순위**: 두 백엔드 다 구현 비용이 있다.
   실제로 어느 쪽이 먼저 필요한지(사용자 인프라에 이미 있는 쪽)에 따라
   Phase 2 순서를 정하는 게 낫다.
3. **Purger(§4)를 이번 범위에 포함할지**: GDPR류 요구가 당장 없다면
   Phase 2 이후로 미뤄도 된다.
4. **notebook_history/service_history를 이 레이어로 옮길 필요가 실제로
   생기는 시점**: §1에서 지금은 제외했지만, 향후 볼륨이 커지면(예:
   notebook auto-restart가 매우 잦아진다면) 재검토 대상이 될 수 있다.
5. **메트릭 조회의 배치/페이지네이션**: §8.3에서 확인된 대로
   `ExperimentDetailPanel`이 실험의 run마다 개별 GET을 병렬로 날린다.
   이 설계(백엔드 교체)와 별개로 언젠가 배치 조회 엔드포인트가
   필요한지는 이 문서 범위 밖의 별도 프론트엔드/API 설계 결정이다.
6. **`/events`가 죽은 코드인지 미완성 스캐폴딩인지**: §8.1.1에서
   확인된 대로 `internal/event.Hub`/`/events`/`eventsStreamURL()`은
   현재 프론트엔드에도 federation relay에도 소비자가 없다 — 여러
   매니저가 여전히 `events.Publish(...)`를 호출하고 있는 걸 보면
   원래는 알림 같은 기능을 위해 만들어 뒀다가 프론트엔드 쪽 소비
   구현이 빠진 것으로 보인다. **(해소됨, 2026-08-27)** —
   [alerting-notifications.md](alerting-notifications.md)가 이 버스의
   첫 실제 소비자를 설계했다: 알림 엔진이 `event.Bus`를 구독해 규칙
   매칭 후 Slack/webhook/이메일로 전달한다. 첫 소비자가 프론트엔드가
   아니라 서버 내부 alerting engine이 된다는 점에서, §8.1.1의
   Centrifuge 재검토 조건("`/events`를 실제로 구독하는 프론트엔드
   기능이 생기는 시점")도 "이 alerting engine이 실제로 구현되는
   시점"으로 갱신해야 한다 — in-process 구독자 하나뿐이면 여전히
   Centrifuge가 필요 없고, 프론트엔드가 나중에 실시간 알림 UI(알림
   벨 등)를 위해 별도로 `/events`를 구독하게 되면 그때 다시 판단한다.

## 11. 설계 불변 조건 (요약)

1. `logs`/`run_metrics`의 삭제는 run/schedule retention과 완전히
   독립적이다 — 서로 다른 트리거, 서로 다른 설정.
2. `LogBackend`/`MetricBackend` 인터페이스에는 Delete가 없다. 삭제가
   필요하면 별도 `Purger`를 명시적으로 호출해야 한다.
3. 백엔드는 URL 스킴 기반 설정으로 고른다 — Go 코드 수정 없이 배포
   설정만으로 교체 가능해야 한다.
4. 로그와 메트릭은 서로 다른 백엔드로 독립적으로 붙일 수 있어야 한다.
5. 아무 설정도 바꾸지 않은 기존 배포는 이 변경 이전과 동일하게
   동작해야 한다 (기본값 = 현재 sqlite/postgres 동작, retention 무제한).
6. API 계약(엔드포인트 경로, 응답 shape)은 백엔드 교체로 바뀌지 않는다
   — 프론트엔드는 백엔드가 sqlite든 ClickHouse든 같은 방식으로
   호출한다. capability 확산(§8.2)과 에러 구분(§8.5)은 이 계약 위에
   얹는 선택적 개선이지, 계약 자체의 변경이 아니다.
