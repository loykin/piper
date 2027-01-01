# Alerting/Notifications: 실패·상태·메트릭 알림 설계안

> 상태: 제안(Proposed) — 아직 결정되지 않음, 리뷰 대기
> 작성일: 2026-08-27
> 관련 문서: [stats-history-store.md](stats-history-store.md) (로그/메트릭
> 저장소 설계, `run_metrics`/`event.Bus`를 공유),
> [federated-piper.md](federated-piper.md) (Member 실행 소유권 모델)

## 0. 목적

현재 Piper에는 알림이 사실상 없다.

> **Run 실패, 서비스/노트북 상태 전환, ML 메트릭 임계값 이탈을 Slack/webhook/이메일로
> 알리려면 Piper를 라이브러리로 임베딩해서 Go 코드(`Hooks.OnRunEnd` 등)를
> 작성하는 것 말고는 방법이 없다.** 설정 파일 한 줄로 켤 수 있는 알림
> 기능이 전혀 없고, 파이프라인 YAML 레벨에서도 실패 시 알림을 넣을
> 방법이 없다(`on_success.deploy`만 있고 `on_failure`가 아예 없음).

이 설계는 이 갭을 메운다 — 단, 기존 `Hooks`(Go 임베딩 확장점)를
대체하는 게 아니라 그 위에 **무코드 계층**을 하나 추가하는 것이다.

## 1. 범위: 두 개의 서로 다른 사용자

Kubeflow/SageMaker 대비 조사에서 확인한 대로, 알림은 실제로 두 가지
다른 사람이 다른 방식으로 필요로 한다. 이 둘을 하나로 뭉치면 안 된다.

| 사용자 | 필요한 것 | Kubeflow/SageMaker의 대응 | Piper의 대응 위치 |
|---|---|---|---|
| **파이프라인 작성자** — "이 파이프라인이 실패하면 나한테 알려줘" | YAML 안에서 선언, 플랫폼 재컴파일 불필요 | Argo Workflow `onExit` 핸들러 (파이프라인 YAML에 알림 스텝을 직접 넣음) | §3 파이프라인 YAML `on_success`/`on_failure`의 `notify` 액션 |
| **플랫폼 운영자** — "이 프로젝트의 어떤 run이든 실패하면", "이 메트릭이 임계값을 넘으면" | 프로젝트 범위 규칙, 코드 작성 불필요, UI로 관리 | EventBridge 규칙(SageMaker), Alertmanager 규칙(Kubeflow 인프라 레벨) | §4.2 Alert Rule 리소스 (DB/API/UI로 CRUD) |

기존 `Hooks.OnRunEnd`(Go 임베딩)는 그대로 남는다 — 이 설계가 다루지
못하는 임의의 복잡한 로직(사내 티켓 시스템 연동 등)을 위한 escape
hatch로 계속 쓸 수 있다. 이 설계는 "80%의 흔한 케이스(Slack/webhook/
이메일로 실패·임계값 알림)"를 무코드로 만드는 것이 목적이지, Hooks를
없애는 게 아니다.

## 2. 핵심 원칙

1. **무코드가 기본값이다.** 설정 파일 또는 파이프라인 YAML만으로
   동작해야 한다. Go 코드 작성은 이 설계의 범위 밖(Hooks가 계속 담당).
2. **새 이벤트 시스템을 만들지 않는다.** `internal/event.Bus`(`/events`가
   쓰는 바로 그 in-process pub/sub)가 이미 `run.status`/
   `service.status`/`notebook.status` 등을 publish하고 있다
   ([stats-history-store.md](stats-history-store.md) §10 열린 질문
   6번에서 "소비자가 없는 죽은 코드"로 봤던 바로 그 버스). 알림
   dispatcher는 이 버스의 **첫 번째 실제 소비자**가 된다 — 새 이벤트
   소스를 만드는 게 아니라 이미 있는 걸 마저 쓰는 것이다.
3. **Notifier도 URL 스킴 기반으로 고른다** — `storage.Open`
   (`pkg/storage/helpers.go`), 그리고 이번에 제안한
   `statsstore.Open`([stats-history-store.md](stats-history-store.md) §3)과
   같은 패턴. Slack Incoming Webhook은 결국 URL에 POST하는 것이라
   `webhook://`/`slack://`로 일반화할 수 있다.
4. **알림 발송은 실행에 영향을 주지 않는다.** Notifier 호출이 느리거나
   실패해도 run/step의 상태나 진행에는 어떤 영향도 없다 — best-effort,
   fire-and-forget, 타임아웃 짧게, 실패는 로그만 남기고 조용히 넘어간다.
   알림 발송 실패가 run을 막거나 지연시키면 안 된다.
5. **알림 폭주(alert storm)를 막는 장치가 기본 포함돼야 한다.** 예를
   들어 스케줄이 5분마다 계속 실패하면 5분마다 Slack 메시지가
   쌓인다 — 규칙 단위 cooldown/dedup이 없으면 알림 자체가 노이즈가
   된다 (§4.2).

## 3. 파이프라인 YAML 레벨 — `on_failure` 추가, `notify` 액션 일반화

현재 `pkg/pipeline/spec.go:146,155-158`:

```go
type Spec struct {
    // ...
    OnSuccess *OnSuccess `yaml:"on_success,omitempty"`
}

type OnSuccess struct {
    Deploy *DeployTrigger `yaml:"deploy,omitempty"`
}
```

`on_failure`가 없는 게 비대칭이다 — 실패 알림이 성공 알림보다 더
급한 경우가 많다. `OnSuccess`/`OnFailure`를 액션 목록으로 일반화한다.

```go
type Spec struct {
    OnSuccess *OnOutcome `yaml:"on_success,omitempty"`
    OnFailure *OnOutcome `yaml:"on_failure,omitempty"` // 신규
}

// OnOutcome defines actions to run when a run reaches a terminal outcome.
type OnOutcome struct {
    Deploy *DeployTrigger    `yaml:"deploy,omitempty"`   // on_success 전용, 기존 동작 유지
    Notify []NotifyAction    `yaml:"notify,omitempty"`   // 신규, on_success/on_failure 둘 다
}

type NotifyAction struct {
    Channel string            `yaml:"channel"`           // "slack://...", "webhook://...", "smtp://..."
    Message string            `yaml:"message,omitempty"` // 템플릿, 비면 기본 메시지
}
```

```yaml
# 예시
on_failure:
  notify:
    - channel: "slack://ops-channel"
      message: "Pipeline {{.PipelineName}} failed: run {{.RunID}}"
on_success:
  deploy:
    service: my-service
    artifact: train/model
  notify:
    - channel: "slack://ml-team"
```

`channel`에 실제 webhook URL을 그대로 박아 넣지 않는다 — 크리덴셜과
동일하게 `credentialRef`로 시스템 등록 채널을 참조하는 편이 낫다
(§4.3 참고, secret 노출 방지는 이미 `storage.CredentialRef` 선례가
있다).

## 4. 채널과 규칙 — 둘 다 UI로 관리하는 DB 리소스

**정정: 채널/규칙을 서버 설정 YAML(파일 수정 + 재시작)로 관리하는
초안은 폐기한다.** 이 기능은 UI에 노출돼야 한다는 요구가 명확하므로,
Credential/Schedule/Notebook 같은 기존 리소스들과 똑같이 **DB에
저장되고 API로 CRUD되고 UI로 관리되는 리소스**여야 한다 — 설정
파일을 고치고 프로세스를 재시작해야만 알림 채널 하나를 추가할 수
있다면 "무코드"라는 이 설계의 목적(§2.1)에 안 맞는다.

### 4.1 채널 = 새로운 Credential 종류 (새 리소스를 만들지 않는다)

여기서 새 "채널" 리소스를 따로 만들 필요가 없다는 걸 발견했다 —
Piper에 이미 `Credential` 리소스가 있고(`pkg/credential`,
`CredentialsPage.tsx`), `kind`가 `generic`/`git`/`s3`/`gcs`/`azure`로
나뉘며, **연결 테스트 기능까지 이미 있다**
(`TestCredentialRequest`/`TestCredentialResult`, `last_tested_at`/
`last_test_ok`/`last_test_message` 필드,
`frontend/src/features/credentials/types.ts:18-30`). 알림 채널은
정확히 이 모양이다 — "이름 + 종류 + 시크릿 데이터 + 연결 테스트".

`Credential.Kind`에 세 가지를 추가한다.

| Kind | `data` 필드 | 연결 테스트(`Test`) |
|---|---|---|
| `slack` | `webhook_url` | 실제로 테스트 메시지 하나를 그 webhook으로 발송 |
| `webhook` | `url`, (옵션) `header_*` | 테스트 payload POST |
| `smtp` | `host`, `port`, `user`, `password`, `from` | 테스트 이메일 발송 |

이렇게 하면:
- **새 백엔드 리소스가 필요 없다** — `pkg/credential`의 model/
  repository/handler/migration에 kind 세 개와 그에 맞는 `Test()`
  구현만 추가한다.
- **새 UI가 필요 없다** — `CredentialsPage.tsx`/
  `CredentialCreatePage.tsx`/`CredentialDetailPanel.tsx`가 이미
  kind별로 필드를 분기하는 구조이므로(s3/gcs/azure가 이미 서로 다른
  필드를 요구), slack/webhook/smtp 케이스만 추가하면 된다. "테스트"
  버튼도 이미 있는 UI를 그대로 쓴다 — 실제로 Slack에 테스트 메시지가
  가는지 눈으로 확인 가능.
- 파이프라인 YAML(§3)과 Rule(§4.2)의 채널 참조는 다른 곳의
  `credentialRef`와 완전히 같은 개념이 된다(`storage.StorageConfig.CredentialRef`,
  `config.go:126-150`) — 새로운 참조 방식을 하나 더 만들지 않는다.

### 4.2 Alert Rule — 신규 프로젝트 범위 리소스

Rule은 실제로 새로운 리소스다(Credential처럼 재사용할 기존 개념이
없다). `pkg/serving`/`pkg/notebook`과 같은 모양으로 `pkg/alerting`을
신설한다: model, repository(`Create`/`Get`/`List`/`Update`/`Delete`),
`internal/store/{sqlite,postgres}` 구현, migration, `handler.go`
(REST), 그리고 §6의 프론트엔드 리소스 페이지.

```go
package alerting

type Rule struct {
    ID         string
    ProjectID  string
    Name       string
    On         string    // "event" | "metric"
    EventType  string    // on=event일 때: "run.status" 등
    When       string    // on=event일 때: 조건 표현식 (§8 열린 질문 1)
    MetricKey  string    // on=metric일 때
    Condition  string    // on=metric일 때: "< 0.8" 등
    Notify     []string  // credentialRef 목록 — 여러 채널로 동시 발송(아래 참고)
    Cooldown   time.Duration
    Enabled    bool
    CreatedBy  string
    CreatedAt  time.Time
    LastFiredAt *time.Time // Credential의 last_used_at과 같은 역할
}
```

```yaml
# 참고용 — 실제로는 API/UI로 생성되지만 개념은 이렇다
name: run-failures
on: event
event_type: "run.status"
when: 'fields.status == "failed"'
notify: ["ops-slack", "oncall-pagerduty-webhook"]   # 여러 채널, 팬아웃
cooldown: 5m
```

Rule은 **프로젝트 범위**다 — 지금 서 있는 다른 모든 리소스(Credential,
Schedule, Notebook)와 마찬가지로 프로젝트 멤버가 자기 프로젝트
안에서 관리한다. 이전 초안의 "프로젝트를 비우면 시스템 전체"라는
system-wide scope 개념은 뺐다 — 실제 필요가 확인되지 않은 채로
권한 모델(누가 시스템 전체 규칙을 만들 수 있는가)까지 새로 설계하게
만드는 과설계였다(§8 열린 질문에 재검토 항목으로 남김).

### 4.3 여러 채널로 동시 발송(팬아웃)

**여러 채널에 동시에 던지는 것도 고려했다** — 그리고 초안에 있던
비일관성을 여기서 고친다. §3의 파이프라인 YAML `notify`는 처음부터
리스트(`[]NotifyAction`)였지만, 이 섹션의 Rule은 초안에서
`notify: "slack://ops-channel"`처럼 문자열 하나였다 — 이제 Rule도
`Notify []string`(credentialRef 목록)으로 통일한다.

팬아웃 시맨틱은 다음과 같다.

- 각 채널은 **독립적으로, 병렬로** 호출한다 — 하나가 느리거나
  실패해도 다른 채널 발송을 막지 않는다(§2.4 best-effort 원칙의
  당연한 확장).
- 실패는 채널별로 따로 기록한다 — "3개 중 2개 성공, 1개 실패
  (사유: X)"처럼 전체를 all-or-nothing으로 취급하지 않는다.
- Cooldown은 **Rule 단위**로 하나만 추적한다(§5) — 채널마다 따로
  추적하지 않는다. 한 Rule이 여러 채널로 팬아웃해도 "이 규칙이 얼마나
  자주 울렸는가"는 하나의 개념이다.
- Alertmanager의 `receiver`(하나의 논리적 이름이 여러 물리적 채널로
  펼쳐지는 그룹) 같은 별도의 "채널 그룹" 리소스는 만들지 않는다 —
  Rule의 `Notify` 리스트 자체가 그 역할을 한다. 여러 Rule이 같은
  채널 조합을 반복해서 쓰게 되면 그때 그룹 개념을 재검토한다(§8).

## 5. 아키텍처

```
pkg/notify/                     (신규, storage/statsstore와 같은 embeddable public 패키지)
  notify.go                     -- Message, Notifier 인터페이스
  open.go                       -- Open(url) (Notifier, error) — Credential의 slack/webhook/smtp
                                    데이터(§4.1)를 URL로 조립해서 넘겨준다
  webhookbackend/                -- webhook://, slack:// (Slack Incoming Webhook JSON shape)
  smtpbackend/                    -- smtp:// (이메일)

pkg/alerting/                    (신규 — §4.2 Rule 리소스, pkg/serving과 같은 모양)
  model.go                       -- Rule
  repository.go                  -- Create/Get/List/Update/Delete (프로젝트 범위)
  handler.go                     -- REST: /alert-rules

internal/alerting/               (신규)
  engine.go                      -- event.Bus 구독, DB에서 활성 Rule 조회 후 평가,
                                    cooldown 추적, notify 호출(팬아웃, §4.3)
```

Rule은 §4.2에서 정정한 대로 서버 설정 파일이 아니라 DB에서 읽는다 —
`internal/alerting.Engine`은 기동 시 `pkg/alerting` 리포지토리로부터
활성(`Enabled=true`) Rule 목록을 읽고, Rule이 API로 생성/수정/삭제될
때마다 그 목록을 갱신한다(Credential이 캐시 없이 바로 반영되는 것과
같은 방식 — Rule 개수가 알림 폭주 방지 설계상 원래 적어야 정상이므로
in-memory 목록으로 충분하다).

```go
package notify

type Message struct {
    Title  string
    Body   string
    Fields map[string]any // project_id, run_id, status 등 컨텍스트
}

// Notifier sends a message to one external channel. Best-effort — callers
// must not let a Notifier failure affect run/step execution (§2.4).
type Notifier interface {
    Send(ctx context.Context, msg Message) error
}
```

`internal/alerting.Engine`은 `event.Bus.Subscribe()`로 하나의 구독을
열고(`serve.go:631`의 `/events` 핸들러가 `Subscribe()`하는 것과 같은
방식으로 in-process Hub에 붙는다), 들어오는 이벤트마다 등록된 Rule을
순회해서 매칭되는 것만 각 채널에 `Notifier.Send`를 팬아웃으로(§4.3)
비동기(별도 goroutine, run 실행 경로와 분리) 호출한다. Cooldown은
`(rule id)` 별로 마지막 발송 시각을 메모리에 저장해서 그 이내
재매칭은 건너뛴다(§2.5) — 여러 replica가 없는 Piper의 실행 모델
([federated-piper.md](federated-piper.md) §11.4)에서는 이 in-memory
cooldown으로 충분하고, 별도 분산 dedup 저장소가 필요 없다.

## 6. 프론트엔드 설계

`docs/frontend/develop.md` 컨벤션을 그대로 따른다. §4에서 확인한 대로
"채널"은 새 UI가 필요 없고, "Rule"만 새 UI가 필요하다.

### 6.1 채널 UI — `CredentialsPage`에 3개 kind만 추가

`frontend/src/features/credentials/types.ts:1`의
`CredentialKind`에 `'slack' | 'webhook' | 'smtp'`를 추가한다.

```ts
export type CredentialKind = 'generic' | 'git' | 's3' | 'gcs' | 'azure' | 'slack' | 'webhook' | 'smtp'
```

`CredentialCreatePage.tsx`가 이미 kind별로 입력 필드를 분기하는
구조이므로(s3/gcs/azure가 서로 다른 필드를 쓰는 것과 동일하게), 세
kind에 맞는 필드 분기만 추가한다 — 새 페이지, 새 라우트, 새 리스트
컴포넌트가 필요 없다. "연결 테스트" 버튼도 이미 있는
`TestCredentialRequest`/`TestCredentialResult` 흐름을 그대로 타되,
백엔드의 `Test()` 구현만 kind별로 늘어난다(slack이면 실제 테스트
메시지 발송, smtp면 테스트 메일 발송). `CredentialDetailPanel.tsx`의
`last_tested_at`/`last_test_ok`/`last_test_message` 표시도 그대로
재사용된다 — "Slack 채널이 실제로 도달하는지"를 사용자가 이미 익숙한
화면에서 바로 확인할 수 있다.

### 6.2 Alert Rule UI — 신규 리소스 페이지, 기존 패턴 그대로

`docs/frontend/develop.md`의 "Resource List Interaction Pattern"을
그대로 따르는 신규 기능이다 — 참고 구현은 `CredentialsPage.tsx`(리스트+
SidePanel) 및 `CredentialCreatePage.tsx`(전용 생성 페이지).

```
features/alerting/
  types.ts       -- Rule, CreateRuleRequest 등
  api.ts         -- listRules/createRule/updateRule/deleteRule (projectApi 사용)
  hooks.ts       -- useRules, useCreateRule, ...  (React Query)
  columns.tsx    -- name, on(event/metric 배지), 조건 요약, notify(채널 배지 여러 개), cooldown, last_fired_at, enabled
  components/
    AlertRuleDetailPanel.tsx
pages/alerting/
  AlertRulesPage.tsx        -- DataBodyTemplate + DataGrid + QueryErrorNotice, 페이지네이션(`useRulesPaged`, X-Total-Count)
  AlertRuleCreatePage.tsx   -- React Hook Form + Zod, on=event/metric에 따라 필드 분기
```

- `notify` 필드(여러 채널, §4.3)는 생성 폼에서 **멀티 셀렉트**로
  받는다 — 선택지는 `slack`/`webhook`/`smtp` kind의 Credential 목록
  (기존 `useCredentials()` 훅을 그대로 재사용해서 채워 넣는다, 새
  API 불필요).
- 리스트 컬럼의 `notify`는 배지 여러 개로 렌더링해서 팬아웃 대상이
  한눈에 보이게 한다 — "이 규칙이 어디로 알림을 보내는지"를 목록에서
  바로 알 수 있어야 채널이 여러 개일 때 헷갈리지 않는다.
- `last_fired_at`은 `Credential`의 `last_used_at`과 같은 역할 —
  "이 규칙이 최근에 실제로 울렸는지"를 목록에서 바로 보여준다(Rule이
  한 번도 안 울렸으면 설정이 잘못됐거나 아직 그 상황이 없었다는 뜻이라
  운영자에게 유용한 신호다).
- `enabled` 토글은 목록의 행 액션(`RowActions`)에서 바로 켜고 끌 수
  있게 한다 — Rule을 지우지 않고 잠깐 끄고 싶은 경우(예: 알려진 장애
  대응 중)가 실제로 흔하다.

### 6.3 파이프라인 YAML의 `notify.channel` — 에디터 자동완성은 후순위

§3의 `on_failure.notify[].channel`은 파이프라인 YAML 텍스트 안에
직접 쓰는 필드라 별도 UI 리소스는 아니다. YAML 에디터가 채널 이름을
자동완성해주면 좋겠지만(사용 가능한 slack/webhook/smtp Credential
목록을 보여주는 식), 이건 있으면 좋은 개선이지 이 설계의 필수 범위는
아니다 — §8 열린 질문에 후순위 항목으로 남긴다.

## 7. Kubeflow/SageMaker 대비 이 설계의 위치

| | Kubeflow | SageMaker | 이 설계 후 Piper |
|---|---|---|---|
| 파이프라인 작성자의 실패 알림 | Argo `onExit` 핸들러 (YAML) | 해당 없음(파이프라인 정의에 알림 내장 안 함) | `on_failure.notify` (YAML) |
| 운영자의 상태 전환 규칙 | Alertmanager (인프라 중심) | EventBridge 규칙 (무코드) | Alert Rule, `on: event` (§4.2), UI로 CRUD |
| 메트릭 임계값 알림 | 없음(Katib 전용 기능 없음) | Model Monitor 내장 | Alert Rule, `on: metric` (§4.2) |
| 알림 채널 추상화 | Alertmanager receiver (Slack/PagerDuty/email 다수 내장, 여러 채널 그룹핑) | SNS subscriber (Lambda/email/SMS) | Credential(slack/webhook/smtp, §4.1) + Rule의 `Notify` 리스트로 팬아웃(§4.3) |

이 설계로도 채우지 못하는 것(범위 밖, 별도 논의 필요): PagerDuty/OpsGenie
같은 전문 on-call 라우팅 도구 연동, 복잡한 알림 그룹핑/억제(Alertmanager의
`group_by`/`inhibit_rules`에 대응하는 것은 §4.3의 Rule 단위 cooldown
정도로만 단순화함).

## 8. 열린 질문 (사용자 결정 필요)

1. **`when`/`condition` 표현식 언어**: 문자열 비교 몇 개 수준(`fields.status == "failed"`,
   `accuracy < 0.8`)이면 직접 파싱해도 되지만, 범위가 커지면
   [expr-lang/expr](https://github.com/expr-lang/expr) 같은 기존
   라이브러리를 쓰는 게 나을 수 있다 — 처음부터 규칙 언어를 새로
   설계하지 않는다.
2. **`smtp://` 우선순위**: Slack/webhook만 먼저 만들고 이메일은
   나중으로 미뤄도 되는지 — 실제 수요 확인 후 결정.
2-bis. **Rate-limit 정책**: 지금은 규칙당 단순 cooldown만 제안했다.
   "5번 중 3번 실패하면"처럼 더 정교한 조건이 필요한지는 실사용
   피드백을 보고 결정한다.
3. **파이프라인 YAML의 `notify[].channel`이 프로젝트에 없는
   Credential 이름을 참조하면 어떻게 할지**: 제출 시점에 검증 실패
   (즉시 거부)로 할지, 런타임에 조용히 스킵하고 로그만 남길지 결정이
   필요하다. 이 문서는 전자(제출 시점 검증)를 권장하지만 확정은
   아니다.
3-bis. **파이프라인 YAML 에디터의 채널 자동완성**(§6.3): 있으면
   좋지만 이 설계의 필수 범위는 아니다 — 후순위.
3-ter. **Rule의 system-wide scope**(§4.2에서 뺀 것): 프로젝트를
   넘어 "시스템 전체 run 실패"를 한 규칙으로 받고 싶다는 실제 요구가
   나오면, 그때 권한 모델(누가 시스템 범위 Rule을 만들 수 있는가)과
   함께 재검토한다 — 지금은 프로젝트 범위로 충분하다고 본다.
3-quater. **"채널 그룹" 리소스**(§4.3에서 뺀 것): 여러 Rule이 매번
   같은 채널 조합(예: "Slack + PagerDuty webhook")을 반복해서 쓰게
   되면, Alertmanager의 receiver 그룹과 비슷한 재사용 가능한 채널
   묶음 개념을 추가할지 재검토한다 — 지금은 Rule마다 `Notify` 리스트를
   직접 나열하는 것으로 충분하다고 본다.
4. **`/events` 관련**: 이 설계가 구현되면
   [stats-history-store.md](stats-history-store.md) §10 열린 질문
   6번("`/events`가 죽은 코드인지")이 해소된다 — 이 alerting engine이
   그 첫 소비자가 된다. 그 문서의 §8.1.1 재검토 조건(" `/events`를
   실제로 구독하는 프론트엔드 기능이 생기는 시점")도 갱신 필요:
   이제 "프론트엔드"가 아니라 "이 alerting engine"이 첫 실제 소비자가
   되므로, Centrifuge 재검토 여부도 이 시점에 다시 판단한다.

## 9. 설계 불변 조건 (요약)

1. Notifier 호출은 항상 best-effort다 — 실패해도 run/step 실행에
   영향을 주지 않는다 (§2.4).
2. 알림 규칙 평가는 새 이벤트 시스템이 아니라 기존
   `internal/event.Bus`를 구독하는 방식으로만 이뤄진다 (§2.2).
3. `MetricBackend`/`LogBackend` 인터페이스([stats-history-store.md](stats-history-store.md) §4)에는
   알림 관련 메서드를 추가하지 않는다 — 알림은 별도 이벤트 구독으로
   붙는다, 저장 인터페이스의 책임이 아니다.
4. 규칙당 cooldown 없이 무제한 발송하는 경로를 허용하지 않는다 (§2.5).
5. 파이프라인 YAML은 실제 webhook URL/secret을 직접 담지 않는다 —
   항상 프로젝트에 등록된 Credential 이름을 참조한다 (§4.1, §4.3).
6. `Hooks.OnRunEnd` 등 기존 Go 레벨 확장점은 유지된다 — 이 설계는
   그 위에 무코드 계층을 추가하는 것이지 대체가 아니다 (§1).
7. 채널(Credential)/Rule은 서버 설정 파일이 아니라 DB에 저장되고
   API/UI로 CRUD된다 — 재시작 없이 추가/수정/삭제 가능해야 한다
   (§4).
8. 여러 채널로의 팬아웃은 채널별 독립 실행이다 — 하나의 실패가
   다른 채널의 발송을 막거나, 발송 자체를 all-or-nothing 트랜잭션으로
   묶지 않는다 (§4.3).
