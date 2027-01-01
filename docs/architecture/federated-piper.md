# Federated Piper: 결정 배경과 목표 아키텍처

> 상태: 결정(Decided)  
> 결정일: 2026-08-11  
> 선택: `standalone-piper-review`의 실행 소유권 + Federated Home-Member  
> 폐기: 중앙 master-worker 모델과 worker-owned scheduling 모델

## 1. 결정 요약

Piper의 핵심 실행 모델에서 master-worker 구조를 제거한다. 제품 관리 모델은
하나의 논리적 Home과 하나 이상의 실행 Member로 구성한다.

각 Piper 설치본은 설치 시 Baremetal(Process), Docker, Kubernetes 중 하나의
runtime을 선택하며, 해당 runtime scope 안에서 API, scheduling, 실행, 상태,
storage 및 recovery를 직접 소유한다.

~~~text
Piper
  → Scheduler / Controllers
  → Selected Runtime
      ├── Process
      ├── Docker
      └── Kubernetes
  → Repository and Storage
~~~

하나의 중앙 Piper가 여러 host, Docker daemon 또는 Kubernetes cluster를
worker로 묶어 하나의 compute pool처럼 관리하지 않는다. 다른 실행 환경이
필요하면 그 환경에 독립 Member Piper를 설치하고 Home에 outbound tunnel로
연결한다. Home은 사용자, Project membership, Member registry, UI와 API relay를
소유하지만 Run 또는 DAG scheduling을 소유하지 않는다.

이 결정은 세 브랜치의 현재 구현 완성도를 비교한 결과가 아니다. 세 방식이
모두 완성됐다고 가정하고도, 장기 유지보수성, 사용성, 장애 경계 및 상태
소유권의 일관성을 기준으로 Standalone 모델을 선택한다.

이 문서는 세 대안 중 해당 구조를 선택하게 된 배경과 분석, 최종 Home-Member
구조와 전환 계획을 함께 기록하는 canonical architecture document다.

## 2. 최초 목표와 master-worker 모델

초기 목표는 하나의 Piper에서 여러 Baremetal host, Docker host 및 Kubernetes
cluster를 통합 관리하는 것이었다.

이를 위해 다음 구조를 선택했다.

~~~text
Master
  ├── API / UI / DB
  ├── DAG Scheduler
  ├── Worker Registry and Placement
  └── Dispatch Tunnel
       ├── Baremetal Worker
       ├── Docker Worker
       └── Kubernetes Worker
~~~

Master는 DAG 진행, retry, timeout, cancel 및 최종 상태를 판단하고, Worker는
선택된 infrastructure에서 step을 실행하는 remote executor 역할을 맡았다.

이 구조는 다음 가정을 전제로 했다.

1. Worker들은 workload 실행 관점에서 서로 대체 가능하다.
2. 모든 Worker가 공통 artifact storage에 접근할 수 있다.
3. DAG step을 다른 Worker에서 실행해도 동일한 의미를 가진다.
4. Runtime 차이는 manifest와 placement 설정으로 안전하게 흡수할 수 있다.
5. Worker 장애 시 다른 Worker에서 실행을 이어가거나 재시도할 수 있다.

구현과 운영을 검토하면서 이 가정들이 일반적으로 성립하지 않는다는 문제가
드러났다.

## 3. 발생한 핵심 문제

### 3.1 DAG와 실행 지역성

DAG는 단순한 독립 task 목록이 아니다. 인접한 step은 다음과 같은 암묵적
상태를 공유할 수 있다.

- 작업 디렉터리와 생성 파일
- Container volume 또는 Kubernetes PVC
- 로컬 cache와 dependency
- 같은 VPC 또는 cluster 내부 endpoint
- 동일 runtime에만 존재하는 credential과 service account
- 이전 step이 생성한 process, socket, database 또는 외부 resource

Step마다 다른 Worker를 선택할 수 있으면 manifest에 명시되지 않은 지역성과
side effect 때문에 실행 결과가 placement에 따라 달라질 수 있다.

이를 막기 위해 필요한 조건을 모두 manifest에 표현하려 하면 사용자는
pipeline logic뿐 아니라 infrastructure topology까지 정확히 기술해야 한다.
설정의 조합이 늘어날수록 정상 동작 경로보다 잘못된 조합과 장애 가능성이 더
빠르게 증가한다.

### 3.2 전역 storage 가정

서로 다른 Worker에서 DAG를 실행하려면 모든 Worker가 동일 artifact를 읽고
쓸 수 있어야 한다. 이를 위해 S3-compatible storage 또는 HTTP storage를
전역 전달 계층으로 두는 방식을 검토했다.

그러나 실제 환경에는 다음 차이가 있다.

- Kubernetes cluster가 폐쇄망 안에 있을 수 있다.
- Baremetal 또는 Docker node가 object storage endpoint에 접근하지 못할 수 있다.
- Cluster와 node마다 DNS, proxy, CA 및 firewall 정책이 다를 수 있다.
- Storage credential 전달 방식이 Process, Docker, Kubernetes마다 다르다.
- Master의 local filesystem을 원격 Worker에 노출하면 별도 HTTP endpoint와
  인증, 가용성 및 보안 정책이 필요하다.
- Worker가 자체 storage를 소유하면 Master가 artifact 위치와 수명을 일관되게
  관리하기 어렵다.

따라서 전역 storage는 단순한 URL 설정이 아니었다. Network 연결성,
credential distribution, secret exposure, retry, consistency 및 lifecycle을
포함하는 별도의 분산 시스템 문제가 되었다.

### 3.3 Side effect와 retry

분산 환경에서 timeout 또는 연결 끊김은 workload가 실제로 실패했다는 뜻이
아니다. Master가 응답을 받지 못한 상태에서 다른 Worker에 step을 재실행하면
기존 실행과 새 실행이 동시에 side effect를 만들 수 있다.

예를 들면 다음 문제가 발생할 수 있다.

- 같은 output 또는 model version을 두 번 publish
- 외부 API, database migration 또는 notification을 중복 실행
- 다른 Worker에서 이전 실행의 local state를 찾지 못함
- 기존 Kubernetes Job이 살아 있는데 다른 cluster나 node에서 재실행
- 늦게 도착한 이전 attempt 결과가 최신 상태를 덮어씀

Idempotency key와 compare-and-swap으로 일부 문제를 줄일 수 있지만, 임의의
사용자 workload에 exactly-once side effect를 보장할 수는 없다. Worker 이동
가능성을 유지할수록 사용자가 지켜야 할 조건과 Piper가 조정해야 할 상태가
늘어난다.

### 3.4 설정이 신뢰성에 미치는 영향

멀티 Worker 모델은 사용자가 다음 개념을 함께 이해하도록 요구했다.

- runtime과 Worker ID
- label과 capability
- namespace와 cluster
- Worker별 concurrency와 capacity
- storage URL과 credential reachability
- workload별 placement와 runtime-specific driver 설정

각 설정은 독립적으로 유효해 보여도 조합하면 실행 불가능할 수 있다. 예를
들어 pipeline schema는 유효하지만 선택된 Worker에서 image, volume,
namespace 또는 storage endpoint를 사용할 수 없는 경우다.

결과적으로 설정 유연성이 사용성으로 이어지지 않고, 실행 시점 장애 확률과
QA matrix를 증가시키는 방향으로 작동했다.

## 4. Run을 Worker에 고정한 단계

Cross-worker DAG 문제를 줄이기 위해 하나의 run을 시작 전에 특정 Worker에
고정하는 방향으로 전환했다.

이 결정은 다음 문제를 줄였다.

- Step 사이의 runtime 변경
- Local workspace와 volume 단절
- Run 도중의 cluster 또는 node 이동
- 서로 다른 Worker의 storage 접근성 차이

그러나 동시에 Worker의 의미가 바뀌었다.

Worker가 run 전체에 고정되면 Worker는 단순한 대체 가능한 executor가 아니라
다음을 결정하는 실행 경계가 된다.

- Runtime과 infrastructure
- Network reachability
- Workspace와 volume locality
- Artifact 접근 경로
- Credential 적용 방식
- 실제 workload handle과 recovery 가능성

이 시점부터 Worker 선택은 scheduler의 동적 placement라기보다 사용자가 실행
환경을 사전에 선택하는 행위가 된다. 하나의 Worker가 run 전체의 환경을
결정한다면 중앙 Worker pool의 핵심 가치였던 자유로운 placement와 failover는
사실상 사용하지 않게 된다.

그럼에도 master-worker protocol, heartbeat, lease, registry, capacity,
placement UI 및 remote result 전달 복잡도는 그대로 남는다. 즉 분산 구조의
비용은 유지하면서 분산 배치의 이점은 크게 줄어든다.

## 5. 검토한 대안

### 5.1 대안 A: Master가 DAG를 소유하고 Worker가 step 실행

이 방식은 기존 `master` 브랜치의 개념이다.

#### 장점

- DAG, retry, timeout 및 상태 정책이 Master 한곳에 모인다.
- API와 DB가 authoritative source가 된다.
- 여러 Worker의 전역 quota, priority 및 admission control을 구현하기 쉽다.
- Worker는 infrastructure credential과 실행 권한의 보안 경계가 될 수 있다.
- 하나의 UI에서 여러 host와 cluster를 관리할 수 있다.

#### 발생하는 문제

- Run을 Worker에 고정하면 중앙 placement의 실질적인 가치가 줄어든다.
- Master가 모든 step 전환마다 원격 Worker와 통신해야 한다.
- Master 단절 시 다음 DAG step으로 진행할 수 없다.
- Worker의 실행 상태와 Master의 판단 사이에 불확실한 구간이 생긴다.
- 공통 storage와 cross-network credential 전달이 필수에 가까워진다.
- 여러 runtime 조합을 하나의 schema와 UI에서 안전하게 표현하기 어렵다.
- Worker 수와 infrastructure 조합에 따라 운영 및 QA 범위가 계속 증가한다.

#### 기각 이유

하나의 Piper가 실제로 여러 환경을 동적 compute pool로 사용할 때만 이 비용이
정당화된다. Run을 사전에 한 Worker에 고정해야 안전하다는 결론과 동시에
유지하기에는 구조적 이점이 부족하다.

### 5.2 대안 B: Worker가 Run과 DAG scheduling을 소유

이 방식은 `worker-state-ownership` 브랜치의 개념이다. Master는 run을 Worker
하나에 전달하고, Worker가 dependency promotion, retry, timeout 및 finalize를
판단한다.

#### 장점

- Run이 하나의 runtime과 network boundary 안에 머문다.
- Master 또는 tunnel이 일시적으로 unavailable이어도 실행을 계속할 수 있다.
- Step별 dispatch 왕복이 줄어든다.
- Scheduler 부하를 Worker들에 분산할 수 있다.
- Worker-local workspace와 runtime handle을 활용하기 쉽다.

#### 발생하는 문제

상태 소유권이 다음과 같이 나뉜다.

| 상태 또는 결정 | 소유자 |
|---|---|
| 사용자 API와 Run record | Master |
| Worker 배치와 권한 확인 | Master |
| DAG 진행과 retry 판단 | Worker |
| 실행 handle과 local workspace | Worker |
| 취소 의도 | Master |
| 실제 취소와 finalize | Worker |
| 최종 영속 상태 | Master DB |
| 단절 중 상태 전달 | Worker outbox |
| 복구용 dispatch와 credential 정보 | Worker local state |

이 구조에서는 Master DB, Worker memory, Worker disk, runtime object 및 tunnel
outbox를 계속 reconcile해야 한다.

추가로 다음 비용이 발생한다.

- Worker가 durable state와 backup이 필요한 stateful component가 된다.
- Worker 교체와 rolling upgrade가 진행 중인 run에 영향을 준다.
- Worker version마다 scheduler 정책이 달라질 수 있다.
- Scheduler 정책을 변경할 때 전체 Worker fleet을 업그레이드해야 한다.
- Global quota, fairness 및 priority를 Worker 사이에서 일관되게 적용하기 어렵다.
- Run이 Worker에 강하게 결합되어 장애 시 다른 Worker로 이전하기 어렵다.
- Secret-bearing dispatch 정보를 복구하기 위해 Worker에 보관할 유인이 생긴다.
- 장애 분석 시 Master와 해당 Worker 양쪽의 상태와 로그가 필요하다.

#### 기각 이유

Worker가 scheduler, runtime, storage locality 및 recovery를 소유한다면 이미
독립적인 execution cell에 가깝다. 그러나 이 대안은 API, DB와 최종 상태
권한을 Master에 남겨 완전한 독립성을 얻지 못한다.

Worker를 충분히 단순한 executor로 남기지도 않고 완전한 Piper로 승격하지도
않는 중간 구조이므로, 세 대안 중 분산 상태와 유지보수 비용이 가장 크다.

### 5.3 대안 C: Standalone Piper가 하나의 Runtime scope를 소유

이 방식은 `standalone-piper-review` 브랜치의 목표 개념이다.

각 설치본은 다음 중 하나를 선택한다.

- Baremetal(Process): Piper가 실행되는 한 host
- Docker: Piper에 연결된 한 Docker daemon
- Kubernetes: Piper가 설치되거나 연결된 한 cluster와 허용 namespace

Piper는 선택된 runtime을 in-process controller로 직접 사용하며, 외부 Worker를
등록하거나 workload를 다른 Piper로 dispatch하지 않는다.

#### 장점

- Scheduler, runtime, DB, storage 접근성과 recovery가 같은 failure domain에
  위치한다.
- Worker registry, tunnel, heartbeat, lease 및 remote result protocol이
  필요 없다.
- 사용자에게 Worker, capability, label 및 placement를 노출하지 않아도 된다.
- Runtime은 run마다 달라지는 선택이 아니라 설치 시 검증되는 속성이 된다.
- Local filesystem, Docker volume, Kubernetes PVC 등 runtime-native storage를
  직접 사용할 수 있다.
- S3/HTTP storage를 모든 환경을 연결하기 위한 필수 조건으로 강제하지 않는다.
- Pipeline, Notebook 및 Serving이 같은 storage와 network scope를 공유한다.
- Runtime별 장애와 설정을 해당 설치본 안에서 독립적으로 다룰 수 있다.
- Scheduler 정책은 Piper 한곳에서 업그레이드한다.
- 제품 설명과 운영 mental model이 단순해진다.

#### 감수하는 단점

- 하나의 Piper가 여러 host 또는 cluster를 통합 scheduling하지 않는다.
- Baremetal 다중 host pool을 제공하지 않는다.
- 원격 Docker daemon fleet을 관리하지 않는다.
- 여러 Kubernetes cluster를 하나의 compute pool로 합치지 않는다.
- 다른 Piper로 workload를 자동 failover하지 않는다.
- Standalone 실행 core만으로는 여러 Piper의 통합 UI와 중앙 관리를 제공하지
  않는다. 최종 선택에서는 이 단점을 실행 소유권과 분리된 Home으로 보완한다.
- Piper controller가 unavailable하면 새로운 DAG 전환과 API 관찰이 중단된다.
- Piper process가 해당 runtime의 실행 권한을 직접 가져야 한다.

#### 선택 이유

감수하는 단점은 사용하지 않기로 결정한 제품 범위다. 반면 제거되는 복잡도는
모든 사용자와 모든 실행에 지속적으로 영향을 주는 비용이다.

Standalone은 함께 움직여야 하는 scheduler, runtime, network 및 storage의
경계를 하나의 Piper 설치본으로 일치시킨다. 세 대안 중 실제 실행의
authoritative owner가 가장 명확하며, 문제를 다른 process로 이전하지 않고
분산 경계 자체를 제거한다.

## 6. 비교 결과

이 표는 세 가지 **실행 소유권 모델**을 비교한다. 최종 제품에서 Standalone
실행 core 위에 추가하는 Home의 UI, identity, directory와 API relay 기능은
비교 대상에서 제외한다.

| 기준 | Master-owned DAG | Worker-owned DAG | Standalone Piper |
|---|---|---|---|
| 상태 소유권 | 중앙이지만 실행과 분리 | Master와 Worker에 분산 | 한 Piper에 일치 |
| DAG 지역성 | Worker pinning 필요 | Run 단위로 보장 | 설치 scope로 보장 |
| Storage | 전역 접근 경로 필요 | Worker-local과 Master record 조정 필요 | Instance-owned storage |
| Network 단절 | DAG 진행 중단 | 실행 지속 가능 | 실행 core에 remote 경계 없음 |
| Worker 운영 | Registry와 실행 tunnel 필요 | Stateful Worker와 outbox 필요 | 실행 Worker 없음 |
| 업그레이드 | Master와 protocol 호환 필요 | Worker fleet의 scheduler 호환 필요 | Piper instance 단위 |
| 설정 UX | Placement matrix 노출 | Worker 사전 선택 필요 | 설치 시 runtime 하나 선택 |
| 다중 환경 실행 통합 | 가장 강함 | 가능하지만 run은 Worker 고정 | 제공하지 않음; Home은 관리만 통합 |
| 장애 분석 | Master와 Worker 확인 | 분산 상태 전체 확인 | 해당 Piper와 runtime 확인 |
| 장기 유지보수 비용 | 높음 | 가장 높음 | 가장 낮음 |

판단의 핵심은 다음과 같다.

> Worker를 사전에 지정해야만 DAG와 storage를 안전하게 다룰 수 있다면,
> 그 Worker는 더 이상 대체 가능한 실행기가 아니라 독립적인 실행 경계다.

그 실행 경계에 scheduler와 storage ownership까지 필요하다면 Worker로 남겨
Master와 상태를 나누는 대신, 완전한 Piper instance로 만드는 편이 더
일관적이다.

## 7. Storage와 Side effect에 대한 최종 원칙

Standalone 선택이 retry와 side effect 문제를 자동으로 제거하지는 않는다.
실행은 장애 시 at-least-once가 될 수 있으므로 다음 원칙은 계속 필요하다.

- Step과 attempt에 안정적인 identity를 부여한다.
- Retry 가능한 workload는 idempotent하게 작성하도록 명시한다.
- 외부 side effect에는 idempotency key를 전달할 수 있어야 한다.
- Side effect가 안전하지 않은 step은 retry를 비활성화할 수 있어야 한다.
- Runtime recovery를 먼저 시도하고, 기존 실행이 없다고 확인한 뒤 재실행한다.
- Attempt별 임시 output과 성공한 artifact의 commit을 구분한다.
- Artifact는 논리적 ID와 immutable result를 우선한다.

Standalone이 제거하는 것은 side effect 자체가 아니라, 재시도 때 runtime,
node, cluster, network 및 storage 경로까지 달라지는 추가 변수다.

Storage는 해당 Piper가 소유하는 resource로 정의한다.

- Process runtime은 local path 또는 해당 host에서 접근 가능한 storage를 쓴다.
- Docker runtime은 managed volume 또는 해당 host에서 접근 가능한 storage를
  쓴다.
- Kubernetes runtime은 PVC, private endpoint 또는 cluster에서 접근 가능한
  object storage를 쓴다.
- 다른 Piper로 artifact를 옮길 때는 투명한 공유 path가 아니라 명시적인
  export/import 또는 transfer를 사용한다.

## 8. 결정의 구현 결과

최종 실행 구조에서는 다음 개념을 제거한다.

- Master가 Worker를 실행기로 선택하고 지휘하는 제품 역할 구분
- Worker capacity registry, candidate selection과 placement advertisement
- Master-to-worker task dispatch와 worker result protocol
- 공유 Worker token과 Worker별 execution outbox/state directory
- Worker candidate selection과 placement ambiguity
- `placement.worker`와 `placement.label`
- Run별 일반 실행 대상 선택을 위한 `placement.runtime`
- Worker별 Pod policy와 Worker 관리 UI
- Remote result, log, metric push와 reconnect reconciliation
- 전역 StorageURL/StorageToken을 Worker task payload로 전달하는 경로

Outbound tunnel transport 자체는 제거 대상이 아니다. reconnect, keepalive,
priority lane과 stream multiplexing은 Home-Member transport에 재사용할 수 있다.
다만 Worker 명령 protocol은 Project API relay, Member enrollment, 사용자 권한
위임 및 idempotent mutation protocol로 교체한다.

다음 기능은 Piper 내부 runtime contract로 유지하거나 재구성한다.

- Bounded concurrency
- Start, Wait/Observe, Stop 및 Recover
- Timeout, retry 및 cancellation
- Process, container와 Kubernetes workload handle 관리
- Graceful shutdown과 restart recovery
- Log와 metric 수집
- Runtime-native workspace, volume 및 artifact 관리

Pipeline뿐 아니라 Notebook과 Serving도 최종적으로 동일한 runtime ownership
모델을 사용한다. Kubernetes Pipeline만 direct로 실행하고 Notebook/Serving은
compatibility Worker에 남기는 혼합 구조는 전환 중에만 허용하며 최종 구조로
인정하지 않는다.

## 9. 제품 범위에 미치는 결과

Piper는 더 이상 하나의 control plane으로 이질적인 infrastructure fleet을
통합 scheduling하는 제품으로 정의하지 않는다. 대신 관리 진입점은 통합한다.

대신 다음과 같이 정의한다.

> Piper는 하나의 runtime scope 안에서 workload, state 및 storage lifecycle을
> 완결하는 self-contained platform이다.

여러 환경이 필요하면 환경마다 독립 Member Piper를 설치한다.

~~~text
Home
  ├── Local Member · Process
  ├── Member · Docker Host
  └── Member · Kubernetes Cluster
~~~

Home은 사용자와 UI를 한곳에 모으고 Member/Project 탐색, target 선택, 상태
요약과 명시적인 artifact transfer 진입점을 제공한다. 각 Member는 자신의
Run을 끝까지 소유하며 Home은 step scheduling이나 cross-Member failover를
수행하지 않는다.

## 10. Project 기반 Multi-Piper 선택

Standalone Piper는 여러 실행 환경을 사용할 수 없다는 뜻이 아니다. 여러
환경이 필요하면 각 환경에 독립 Piper를 설치하고, 사용자는 Worker나 runtime이
아니라 작업이 귀속될 Project를 선택한다.

~~~text
사용자 선택: Project
관리자 선택: Project의 Owner Member
설치 선택: Member의 Runtime
실행 소유자: 선택된 Member
~~~

이 모델에서 원격 Member 선택은 workload placement가 아니라 Project API target
선택이다. 선택된 Member는 Project의 API, Run, scheduler, runtime, repository 및 storage를
끝까지 소유한다.

### 10.1 Worker 선택과 Project 선택의 차이

기존 Worker 모델은 Run의 authoritative owner와 실제 실행자가 분리된다.

~~~text
Project
  → Run
      → Master가 Worker 선택
          → Worker가 실행
~~~

- Master가 Run과 DAG 상태를 소유한다.
- Worker는 교체 가능한 실행 수단으로 취급된다.
- Master가 placement, retry, failover 및 remote result reconciliation을
  판단해야 한다.
- Storage와 execution handle이 Master-Worker 경계에 걸친다.

Project 기반 모델에서는 Project 선택이 곧 authoritative Owner Member 선택이다.

~~~text
Project
  → Owner Member
      ├── Scheduler
      ├── Runtime
      ├── Repository
      └── Storage
~~~

- Owner Member가 Run 전체를 소유한다.
- 다른 Piper는 Worker나 capacity pool member가 아니다.
- Runtime은 Project 사용자가 매 Run마다 고르는 placement가 아니라 Owner
  Member의 설치 속성이다.
- 사용자는 infrastructure topology 대신 Project라는 업무 경계를 선택한다.

### 10.2 Project identity

서로 다른 Member에 같은 문자열 Project ID가 존재할 수 있으므로 Project의
전역 식별자는 Project ID 하나가 아니라 Home, Member와 Project의 조합이어야
한다.

개념적 식별자는 다음과 같다.

~~~go
type ProjectRef struct {
    HomeID    string
    MemberID  string
    ProjectID string
}

type MemberInfo struct {
    ID          string
    DisplayName string
    Runtime     string
}
~~~

사용자의 active context는 하나의 `ProjectRef`다.

~~~text
Active Context = Home Session + ProjectRef
~~~

Project를 선택하면 API client는 Home에 요청하고, Home은 `MemberID`에 해당하는
local 또는 tunnel transport로 요청을 보낸다. Home이 원격 Project의 Run row나
runtime 상태를 자신의 DB에 authoritative copy처럼 저장하지 않는다.

### 10.3 하나의 Project는 하나의 Owner Member를 가진다

하나의 Project는 한 시점에 정확히 하나의 Owner Member를 가져야 한다.

~~~text
Project A → Member A
Project B → Member B
~~~

다음과 같은 multi-owner Project는 지원하지 않는다.

~~~text
Project A
  ├── Member A
  ├── Member B
  └── Member C
~~~

하나의 Project가 여러 Piper를 execution target으로 가지면 다시 다음 판단이
필요해진다.

- 어느 Piper에서 Run을 실행할 것인가
- Piper별 runtime, network 및 storage 차이를 어떻게 조정할 것인가
- 실패한 Run을 다른 Piper에서 재실행할 것인가
- Artifact와 credential을 어떻게 전달할 것인가
- 늦은 결과와 중복 side effect를 어떻게 처리할 것인가
- 어느 Piper가 cancel과 final state의 권한을 가질 것인가

이는 Piper를 Worker로 이름만 바꾼 기존 master-worker 모델과 같다. 따라서
Run 제출과 모든 mutation은 정확히 하나의 `ProjectRef`를 target으로 해야 한다.

Project의 Owner Member 변경은 automatic placement나 failover가 아니라 명시적인
migration으로 취급한다. Migration은 source Project의 변경 중지, metadata와
artifact export, target import, 무결성 확인 및 ownership 전환 기록을 포함해야
한다.

### 10.4 여러 Project 선택의 허용 범위

여러 Project를 동시에 선택하는 기능은 허용할 수 있지만, 조회와 독립 작업
묶음으로 의미를 제한한다.

#### 통합 조회

여러 Project에 대한 read-only fan-out 조회는 지원할 수 있다.

- Run과 deployment 상태 요약
- 비용 및 resource 사용량 비교
- Health와 alert 확인
- Pipeline, template 및 artifact 검색

각 Piper의 응답은 독립적으로 처리한다. 일부 Piper가 unavailable이어도 전체
응답을 실패시키거나 unavailable Piper의 상태를 추측하지 않는다.

~~~text
Research       Healthy
GPU            Unreachable
Production     Healthy
~~~

#### 독립적인 일괄 제출

동일한 workload를 여러 Project에 제출할 수 있지만, 하나의 분산 Run이나
transaction으로 만들지 않는다.

~~~text
Batch Submission
  ├── Project A → Run A-123
  ├── Project B → Run B-456
  └── Project C → Run C-789
~~~

각 Run은 별도의 identity, 상태, retry, cancel 및 artifact를 가진다. 한 Run의
성공 또는 실패가 다른 Run의 terminal state를 바꾸지 않는다. 상위 UI는 이들을
하나의 `BatchSubmission`으로 묶어 표시할 수 있지만, 실행 ownership은 각
Project의 Owner Member에 남는다.

하나의 DAG를 여러 Project 또는 Piper에 걸쳐 실행하는 기능은 지원하지 않는다.

### 10.5 같은 업무의 여러 Environment

하나의 논리적 업무를 local, GPU, staging 및 production 환경에서 사용해야 할
수 있다. 이 경우 Project를 multi-home으로 만들지 않고 Project Group 또는
Environment mapping을 둔다.

~~~text
Project Group: fraud-detection
  ├── development → Local Piper / fraud-dev
  ├── gpu          → GPU Piper / fraud-gpu
  └── production   → Production Piper / fraud-prod
~~~

각 environment는 독립적인 `ProjectRef`다.

~~~text
fraud-dev  = {piper: local, project: fraud-dev}
fraud-gpu  = {piper: gpu, project: fraud-gpu}
fraud-prod = {piper: prod, project: fraud-prod}
~~~

Project Group은 탐색, 비교와 명시적 배포 promotion을 위한 논리적 묶음이며
다음을 소유하지 않는다.

- Run 또는 DAG 상태
- Scheduler
- Artifact의 authoritative copy
- Cross-Piper transaction
- Automatic failover

### 10.6 Cross-Piper artifact 이동

Project 사이의 artifact 이동은 투명한 global path가 아니라 명시적
export/import 또는 transfer다.

~~~text
GPU Project
  model:v12
      → Export / Transfer
      → Production Project
          model:v12
~~~

Transfer는 다음 정보를 기록해야 한다.

- Source `ProjectRef`와 artifact identity
- Target `ProjectRef`
- Content checksum과 size
- 요청자와 승인 또는 audit 정보
- 복사 시작, 완료 및 실패 상태
- Target에서 생성된 artifact identity와 provenance

Target Piper가 source Piper의 local path를 투명하게 mount하거나 실행 중에
항상 source endpoint에 접근할 수 있다고 가정하지 않는다. 필요한 data는
실행 전에 target storage domain으로 명시적으로 가져온다.

### 10.7 Home UI와 Project 선택

UI와 일반 사용자 관리는 Home에서만 활성화한다. Project Selector는 Owner
Member별 Project를 묶어 표시할 수 있다.

~~~text
Local Member
  Research
  Personal

GPU Member
  Training
  Experiments

Production Member
  Model Serving
~~~

사용자는 Worker나 placement를 선택하지 않는다. Runtime은 Project 옆에 정보로
표시할 수 있지만 실행 target을 매번 조정하는 control로 사용하지 않는다.

브라우저는 Member endpoint로 직접 이동하지 않는다. Home API가 `ProjectRef`로
Owner Member를 찾고 local 또는 tunnel Member transport로 요청을 전달한다.
Member는 UI를 제공하지 않으며 inbound API 노출도 기본 연결 방식으로 사용하지
않는다.

### 10.8 Home의 책임 경계

Home은 선택적 미래 제품이 아니라 최종 관리 topology의 일부다.

~~~text
Logical Home
  ├── UI and user sessions
  ├── User / organization / Project membership
  ├── Member enrollment and Project directory
  ├── Instance and Project discovery
  ├── Health and read-only aggregation
  ├── Active Project target selection
  ├── Explicit batch submission
  └── Explicit artifact transfer

Member Piper
  ├── Authoritative Project
  ├── Authoritative Run
  ├── Scheduler
  ├── Runtime
  └── Storage
~~~

Home은 다음 기능을 소유하지 않는다.

- Step dispatch와 DAG progression
- Runtime placement와 capacity scheduling
- Remote Run의 terminal state 추측
- 다른 Piper에서의 자동 retry 또는 failover
- Artifact의 transparent cross-Piper mount
- 여러 Piper를 하나의 Worker pool로 취급하는 기능

이 경계를 지키면 여러 Project와 원격 Member를 선택할 수 있으면서도 Member의
Standalone 실행 소유권을 유지할 수 있다.

### 10.9 Home-Member cardinality와 연결

~~~text
Project ── 1 Owner Member
Member  ── 1 Logical Home
Home    ── N Members
Project ── N User Clients through Home
~~~

Member는 Home으로 하나의 outbound tunnel을 유지한다. Home이 HA replica 여러
개로 구성될 수는 있지만 모두 동일한 `HomeID`, trust domain과 authoritative
database를 공유해야 한다. 다른 Home으로 변경할 때는 자동 failover가 아니라
명시적인 detach/enroll을 수행한다.

Tunnel 단절 중에도 Member는 기존 Run과 Schedule을 계속 실행하고 local
repository에 상태를 저장한다. Home은 해당 Member를 `unreachable`로 표시할 뿐
Run을 실패로 추정하거나 다른 Member에서 재실행하지 않는다.

### 10.10 사용자와 권한 소유권

사용자, login session, 조직과 Project membership은 Home이 관리한다. Member는
일반 사용자 계정과 사용자 UI를 별도로 관리하지 않는다.

Home은 요청마다 actor, Project, action, target Member, request identity와 짧은
만료 시간을 포함한 서명된 authorization context를 전달한다. Member는 다음을
검증한 후 요청을 실행한다.

- 서명한 Home이 enrollment 때 고정한 `HomeID`와 일치하는가
- audience가 자신의 `MemberID`인가
- 대상 Project의 Owner가 자신인가
- 요청 action이 허용 범위에 포함되는가
- 권한 증명이 만료되지 않았는가
- 같은 idempotency key의 mutation이 이미 처리됐는가

공유 service token 하나가 모든 사용자를 대표하거나 Home의 사전 검사만으로
Member mutation을 허용하지 않는다. Home 장애 시 일반 사용자 접근은 중단될 수
있지만 Member의 기존 실행은 영향을 받지 않는다.

### 10.11 기동 방식과 단계적 구현

최종 component 경계를 나중에 분리하지 않고 최초 구현부터 사용한다.

~~~text
단일 설치
  Home → MemberClient → Local Member → Runtime

원격 설치
  Home → MemberClient → Tunnel Member Client
                         ↓ outbound tunnel
                       Remote Member → Runtime
~~~

Home은 UI와 사용자를 소유하고 필요하면 Local Member를 함께 실행한다. Member
mode는 UI를 비활성화하고 지정된 하나의 Home에 연결한다. Local transport와
tunnel transport는 같은 versioned Member contract를 구현한다.

이 기능을 포함하는 이유는 Piper의 제품 목표가 단일 runtime 도구에 머무르지
않고, 사용자가 하나의 로그인과 Project 선택으로 서로 다른 Docker, Baremetal,
Kubernetes 실행 영역을 관리하는 것이기 때문이다. 중앙 관리가 필요하지 않은
단일 설치도 `Home + Local Member`로 동작하므로 별도의 임시 아키텍처를 만들지
않는다.

초기 범위는 enrollment, Project routing, 권한 위임, 상태 조회와 단일 Project
mutation으로 제한한다. Cross-Member DAG, global scheduling, automatic failover,
live Project migration 및 transparent artifact replication은 포함하지 않는다.

## 11. 목표 component 구조

### 11.1 Home

Home은 사용자에게 노출되는 유일한 관리 진입점이다.

~~~text
Home
  ├── UI
  ├── Authentication / Session
  ├── Organization / Project Membership
  ├── Member Registry / Project Directory
  ├── Authorization Context Issuer
  └── MemberClient
       ├── Local transport
       └── Tunnel transport
~~~

Home의 database에는 사용자, session, membership, Member enrollment,
`ProjectRef`와 Project directory를 저장한다. 원격 Run과 Step row를 authoritative
상태로 복제하지 않는다.

### 11.2 Member

Member는 하나의 runtime scope 안에서 실행을 완결한다.

~~~text
Member Piper
  ├── Project API
  ├── Pipeline Controller
  ├── Notebook Controller
  ├── Serving Controller
  ├── Scheduler / Queue
  ├── RuntimeController
  │    └── Process | Docker | Kubernetes
  ├── Storage Manager
  │    ├── Workspace / Volume
  │    ├── Artifact
  │    └── Cache
  └── Execution Repository
       └── SQLite | PostgreSQL
~~~

Member의 controller와 runtime 사이에는 network protocol이 아니라 내부 runtime
contract를 둔다. 개념적 lifecycle은 다음과 같다.

~~~go
type RuntimeController interface {
    Start(context.Context, Workload) (Handle, error)
    Wait(context.Context, Handle) (Result, error)
    Stop(context.Context, Handle) error
    Recover(context.Context) ([]Handle, error)
}
~~~

실제 interface는 Pipeline, Notebook과 Serving의 lifecycle 차이를 반영할 수
있지만 bounded concurrency, cancellation, observation과 restart recovery를
공통 contract test로 검증해야 한다.

### 11.3 Home-Member 의존 방향

~~~text
UI → Home API → MemberClient → Member Service → RuntimeController
~~~

- Member는 Home database나 repository에 직접 접근하지 않는다.
- Home은 Member의 execution repository에 직접 접근하지 않는다.
- Runtime workload는 Home에 result callback을 보내지 않는다.
- Local transport와 tunnel transport는 동일한 versioned Member contract를
  구현한다.
- 단일 process에서 같은 physical database를 사용하더라도 Home과 Member의
  repository 및 transaction boundary를 분리한다.

### 11.4 Database와 controller replica

SQLite는 단일 controller process, Baremetal/Docker 및 적절한 single-writer
volume을 사용하는 Kubernetes 배포에 적합하다. PostgreSQL은 동시 쓰기, 외부
backup 또는 database lifecycle 분리가 필요한 환경에서 사용할 수 있다.

PostgreSQL 사용 자체가 Member controller의 active-active를 의미하지 않는다.
Queue와 schedule controller가 process-local 상태를 가지는 동안 Member
controller는 1 replica만 지원한다. 다중 replica에는 leader election 또는
DB-backed ownership claim, schedule 중복 방지, recovery fencing이 별도로
필요하다.

## 12. 설계 불변 조건

향후 구현은 다음 조건을 만족해야 한다.

1. 단일 설치도 `Home + Local Member`라는 최종 component 경계를 사용한다.
2. 하나의 Member는 하나의 local host, Docker daemon 또는 Kubernetes cluster
   runtime scope만 관리한다.
3. 하나의 Project는 한 시점에 하나의 Owner Member만 가진다.
4. Member는 한 시점에 하나의 논리적 Home만 신뢰한다.
5. Home은 workload step을 dispatch하지 않고 DAG 진행과 terminal state를
   결정하지 않는다.
6. Member는 다른 Member나 원격 host로 workload를 dispatch하지 않는다.
7. 각 Member는 자신의 Project 실행 상태에 대한 유일한 authoritative owner다.
8. Pipeline, Notebook과 Serving은 동일 Member의 storage domain을 공유할 수
   있어야 한다.
9. 다른 Member로 data가 이동할 때는 명시적인 export/import 또는 transfer
   기록이 남아야 한다.
10. 일반 사용자, session과 Project membership은 Home만 관리한다.
11. Member는 Home이 발급한 authorization context를 target-side에서 검증한다.
12. Local과 tunnel transport는 동일한 versioned Member contract를 구현한다.
13. Tunnel은 API relay이며 Worker task dispatch protocol로 사용하지 않는다.
14. Tunnel 단절은 Member의 기존 Run을 실패시키거나 다른 Member의 retry를
    유발하지 않는다.
15. Kubernetes Pod-to-node placement는 Kubernetes scheduler에 위임한다.
16. RuntimeController는 cancellation, recovery 및 bounded concurrency를
    지원해야 한다.

## 13. 전환 원칙과 구현 계획

이 전환은 실행 경계를 단순화하지만 단순한 wiring 변경은 아니다. 현재 Worker
구현에는 runtime driver 외에도 capacity, cancellation, recovery, result outbox
및 shutdown 동작이 함께 들어 있다. Notebook과 Serving도 master-side
AgentDriver와 worker-side lifecycle이 나뉘어 있다.

### 13.1 현재 동작을 contract로 고정

Pipeline, Notebook과 Serving에 대해 다음 behavior를 runtime contract test로
먼저 고정한다.

- Start와 terminal completion
- Bounded concurrency
- Cancel during start와 cancel while running
- Timeout과 retry
- Piper restart 후 recovery
- Duplicate, stale 및 future result 방지
- Process, container와 Kubernetes Job cleanup
- Log와 metric 수집
- Graceful shutdown

### 13.2 Member runtime 추출

- 기존 Worker에서 gRPC client와 command registration을 execution lifecycle과
  분리한다.
- 기존 runtime driver의 Start, Wait, Stop과 Recover 구현을 재사용한다.
- Result outbox durability를 Member-local repository completion 또는 local
  durable outbox로 대체한다.
- Queue cancellation과 completion validation을 Member runtime에 연결한다.
- Pipeline, Notebook과 Serving을 같은 ownership model로 전환한다.
- Process, Docker와 Kubernetes runtime별 recovery를 검증한다.

Kubernetes Pipeline만 direct runtime을 사용하고 Notebook/Serving은 remote
Worker에 남는 혼합 구조는 전환 중에만 허용한다.

### 13.3 Home과 Local Member 경계 도입

- Home repository와 Member execution repository의 interface를 분리한다.
- `MemberClient`와 versioned request/response contract를 정의한다.
- 최초 단일 설치는 Home이 Local Member를 in-process transport로 호출한다.
- UI는 Home API만 사용하고 Member package나 repository를 직접 참조하지 않는다.
- 사용자, membership과 `ProjectRef`를 Home 소유 데이터로 이동한다.
- Pipeline, Run, Schedule, Notebook, Serving과 artifact는 Member 소유 데이터로
  유지한다.

### 13.4 Remote Member tunnel 도입

기존 gRPC transport의 reconnect, keepalive, priority lane과 stream multiplexing은
검증 후 재사용할 수 있다. Worker-specific protobuf와 command는 제거하고 다음을
정의한다.

- Stable `HomeID`, `MemberID`와 enrollment
- Member별 credential, rotation과 revocation
- Member registration과 Project directory reconciliation
- Versioned Project API request/response
- HTTP, WebSocket, SSE, log 및 notebook stream
- 사용자 authorization context와 target-side validation
- Mutation idempotency key와 결과 불명확 상태 처리
- Tunnel 단절, reconnect와 Home HA semantics

Home이 임의 host를 지정하는 generic TCP proxy는 허용하지 않는다. relay target은
등록된 Member의 고정된 local API로 제한한다.

### 13.5 Config와 기동 mode

최종 배포 mode를 최초 기동부터 명시한다.

~~~yaml
deployment:
  mode: home

runtime:
  enabled: true
  type: docker
~~~

~~~yaml
deployment:
  mode: member

home:
  id: home-production
  url: https://piper.example.com
  enrollment_token: "..."

runtime:
  type: kubernetes
~~~

Home은 Local Member runtime을 선택적으로 함께 실행할 수 있다. Member mode는
UI와 일반 사용자 관리를 비활성화하고 지정된 Home으로 outbound tunnel을
연결한다. Home 변경은 config 수정만으로 끝내지 않고 detach/enroll audit를
남긴다.

### 13.6 Manifest와 저장 데이터 migration

- Non-empty `placement.worker`를 조용히 무시하지 않고 migration 오류를
  제공한 뒤 field를 제거한다.
- `placement.runtime`이 설치 runtime과 다르면 명확히 거부한다.
- 저장된 Pipeline, Notebook과 ModelService manifest를 검사하고 migration
  도구 또는 재저장 경로를 제공한다.
- Notebook volume과 Serving record의 `worker_id`를 Member-local ownership
  metadata로 전환한 뒤 제거한다.
- Worker별 Pod policy는 Member instance-level runtime policy로 전환한다.
- Workspace/volume과 immutable artifact repository를 구분한다.

### 13.7 구현 단계의 범위 제한

초기 Home-Member 범위는 다음으로 제한한다.

- Home + Local Member
- Remote Member enrollment와 outbound tunnel
- Project directory와 단일 Owner Member
- 사용자 권한 위임과 target-side 검증
- Project별 조회와 mutation relay
- Tunnel 연결 상태와 partial failure 표시

Cross-Member DAG, global capacity scheduling, automatic failover, live Project
migration, 여러 Home federation과 transparent artifact replication은 구현하지
않는다.

## 14. QA와 완료 기준

최종 QA는 다음을 실제 배포와 rendered UI를 통해 검증한다.

- Home + Local Process Member
- Home + Remote Docker Member
- Home + Remote Kubernetes Member
- Baremetal, Docker와 Kubernetes Member 동시 등록
- Project Selector를 통한 정확한 Owner Member routing
- Pipeline → Artifact → Notebook/Serving 통합
- Cancel, retry, restart recovery와 storage failure
- Tunnel 단절 중 실행 지속과 재연결 후 상태 조회
- Home HA endpoint 전환과 동일 `HomeID` 검증
- Project별 권한 위임, 회수와 Member-side 거부
- Mutation timeout 후 idempotent 재시도
- 일부 Member unavailable 상태의 통합 조회
- 기존 config, manifest와 data migration

완료 시 README, backend/frontend 개발 지침, deployment/config 문서와 adversarial
QA playbook을 함께 갱신한다. Worker candidate 조합, placement ambiguity 및
step dispatch/result reconciliation QA는 제거하되 Home-Member protocol, 권한과
partial failure QA로 대체한다.

## 15. 재검토 조건

다음 요구가 실제 제품 요구사항으로 확정될 때만 이 결정을 재검토한다.

- 하나의 Piper API가 여러 Baremetal host를 하나의 pool로 scheduling해야 함
- 여러 Docker daemon에 workload를 자동 배치해야 함
- 여러 Kubernetes cluster 사이에서 workload를 자동 배치해야 함
- Run 또는 step을 다른 Piper로 자동 failover해야 함
- 여러 독립 Home 사이에서 사용자, policy와 Project를 federation해야 함
- Home 장애 중에도 신규 사용자 mutation을 받아야 함

재검토 시에도 과거 master-worker protocol을 그대로 복원하지 않는다. 확인된
요구사항, failure model, storage topology 및 두 번째 실제 consumer를 기준으로
새 아키텍처를 설계한다.

## 16. 최종 결과

세 대안 중 `standalone-piper-review`의 방향을 선택한다.

선택 이유는 기능 수가 많거나 현재 구현이 더 완성됐기 때문이 아니다. 원래의
통합 Worker 모델이 안전하게 동작하려면 Worker pinning, 전역 storage,
cross-network credential, stale result 조정 및 side-effect idempotency 같은
추가 조건이 계속 필요했고, Worker를 사전 지정한 뒤에는 이러한 비용을
정당화하던 동적 placement의 가치가 사라졌기 때문이다.

Worker에 DAG ownership을 넘기는 방식은 이 문제를 해결하기보다 Master와
Worker 사이에 새로운 상태 소유권과 recovery protocol을 만들었다.

Standalone 실행 모델은 하나의 Run에 필요한 scheduler, runtime, network,
storage와 상태의 경계를 하나의 Member에 일치시킨다. Federated Home은 사용자,
권한, Project directory와 UI만 통합한다. 이에 따라 원래 목표였던 여러 실행
환경의 통합 사용성을 유지하면서도 Worker pool, cross-node DAG scheduling과
remote result ownership 문제를 다시 도입하지 않는다.

최종 선택은 순수 Standalone 제품도, 기존 Master-Worker도 아니다. 실행은
Standalone이고 관리는 Federation인 `Home + Local/Remote Member` 모델이다.
