# Reconcile 을 짜기 위한 Go 매뉴얼

Kubernetes 컨트롤러의 `Reconcile` 함수를 **읽고 직접 짤 수 있을 정도**까지만 Go 를 정리합니다. Go 전체를 다루지 않고, 컨트롤러 코드에 실제로 나오는 문법과 패턴만 다룹니다.

- 1부: Go 기초 (컨트롤러 코드에 나오는 것만)
- 2부: controller-runtime 으로 Reconcile 짜기
- 3부: 전체 예제 (`Backup` CR → `CronJob` 생성)
- 4부: 자주 하는 실수, 연습 과제
- 다음 단계: [Kubeflow TrainJob 을 만드는 컨트롤러 예제](examples/trainjob-operator/)

> **검증 환경**: Go 1.27.5, Kubebuilder v4.16.0, controller-runtime v0.25 (2026-12).
> 1.13 예제는 `go run` 으로 실행해 예상 출력과 같음을 확인했습니다. 3부 예제는 Kubebuilder 로 만든 프로젝트에 그대로 넣어 `make generate manifests build test` 를 통과했습니다(3.4 의 envtest 테스트). 실제 클러스터에서는 실행하지 않았습니다.
> Kubebuilder 는 버전마다 생성 코드(`init()`, struct tag 등)가 조금씩 다릅니다. 이 문서와 다르면 **생성된 코드를 기준으로** 맞추세요.

---

## 1부. Go 기초

### 1.1 설치와 실행

```bash
brew install go            # macOS
go version

mkdir hello && cd hello
go mod init example.com/hello     # 모듈 이름 (import 경로의 시작)
cat > main.go <<'EOF'
package main

import "fmt"

func main() {
	fmt.Println("hello")
}
EOF
go run .                   # 실행
go build -o hello .        # 바이너리 생성
go vet ./...               # 흔한 실수 검사
gofmt -w .                 # 포맷 (Go 는 포맷이 하나로 정해져 있음)
```

| 파일·명령 | 의미 |
|---|---|
| `go.mod` | 모듈 이름, Go 버전, 의존성 목록 (Python 의 requirements, Node 의 package.json 에 해당) |
| `go.sum` | 의존성 체크섬. 커밋합니다 |
| `go mod tidy` | import 한 패키지를 보고 `go.mod` 를 정리. 의존성 문제가 나면 먼저 이것부터 |

### 1.2 패키지와 import

```go
package controller                      // 디렉터리 하나 = 패키지 하나

import (
	"context"                           // 표준 라이브러리
	"fmt"

	batchv1 "k8s.io/api/batch/v1"       // 별칭(alias) 을 붙여 import
	ctrl "sigs.k8s.io/controller-runtime"
)
```

- **대문자로 시작하면 공개(exported)**, 소문자면 패키지 내부 전용입니다. `client.Client` 는 공개, `finalizerName` 은 내부용입니다.
- 쿠버네티스 API 패키지는 이름이 전부 `v1` 이라서 겹칩니다. 그래서 `corev1`, `batchv1`, `metav1` 같은 **별칭을 붙이는 것이 관례**입니다.
- import 하고 쓰지 않으면 **컴파일 에러**입니다. 쓰지 않는 지역 변수도 에러입니다.

### 1.3 변수, 타입, zero value

```go
var name string              // 선언만 하면 zero value: ""
var count int32              // 0
var ready bool               // false
var p *int32                 // nil

name = "daily"
replicas := int32(3)         // := 는 선언 + 대입 (함수 안에서만)
const finalizerName = "ops.example.com/finalizer"
```

| 타입 | zero value | 컨트롤러에서 |
|---|---|---|
| `string` | `""` | 이름, 메시지 |
| `int32`, `int64` | `0` | replicas(`int32`), generation(`int64`) |
| `bool` | `false` | |
| 포인터, slice, map, interface | `nil` | |
| struct | 각 필드가 zero value | `ctrl.Result{}` = "성공, 재시도 안 함" |

> 쿠버네티스 타입은 정수 크기를 엄격히 구분합니다. `Replicas *int32` 에 `int` 를 넣으면 컴파일 에러이므로 `int32(3)` 처럼 변환합니다.

### 1.4 함수, 다중 반환, 에러 처리

Go 에는 예외(try/catch)가 없습니다. **에러를 마지막 반환값으로 돌려주고, 호출한 쪽이 바로 확인**합니다.

```go
func divide(a, b int) (int, error) {
	if b == 0 {
		return 0, fmt.Errorf("divide by zero: a=%d", a)
	}
	return a / b, nil              // nil = 에러 없음
}

q, err := divide(10, 2)
if err != nil {
	return err                     // 위로 그대로 올림
}
fmt.Println(q)
```

에러를 감싸서(wrap) 맥락을 붙이고, 나중에 원인을 확인할 수 있습니다.

```go
if err := r.Get(ctx, key, &obj); err != nil {
	return fmt.Errorf("get backup %s: %w", key, err)   // %w 로 감싸면 원인 에러가 보존됨
}

errors.Is(err, context.Canceled)   // 감싼 에러 안쪽까지 비교
apierrors.IsNotFound(err)          // 쿠버네티스 API 에러 판별 (2부)
```

- `if err := ...; err != nil { }` 형태는 **if 안에서만 쓰는 변수**를 만듭니다. 컨트롤러 코드에서 가장 많이 보는 줄입니다.
- 반환값을 일부러 버릴 때는 `_` 를 씁니다: `_ = r.Status().Update(ctx, &b)`

### 1.5 struct 와 struct tag

```go
type BackupSpec struct {
	Schedule  string `json:"schedule"`
	Retention int32  `json:"retention,omitempty"`
}

s := BackupSpec{Schedule: "0 2 * * *"}   // 필드 이름으로 초기화 (나머지는 zero value)
s.Retention = 7
```

- 백틱 안의 `json:"..."` 은 **struct tag** 입니다. YAML/JSON 필드 이름이 됩니다. Go 필드는 `Schedule`(대문자)이지만 YAML 에서는 `schedule` 입니다.
- `omitempty`: zero value 이면 JSON 에서 뺍니다. **선택 필드**에 붙입니다.

**임베딩(embedding)**: 필드 이름 없이 타입만 넣으면 그 타입의 필드와 메서드를 바로 쓸 수 있습니다.

```go
type Backup struct {
	metav1.TypeMeta   `json:",inline"`             // apiVersion, kind
	metav1.ObjectMeta `json:"metadata,omitempty"`  // name, namespace, labels ...
	Spec   BackupSpec   `json:"spec,omitempty"`
	Status BackupStatus `json:"status,omitempty"`
}

b.Name          // b.ObjectMeta.Name 을 줄여 쓴 것
b.Namespace
b.Generation    // spec 이 바뀔 때마다 증가
```

### 1.6 포인터 – 컨트롤러 코드에서 제일 헷갈리는 부분

| 문법 | 뜻 |
|---|---|
| `&x` | x 의 주소 (포인터 만들기) |
| `*p` | 포인터가 가리키는 값 |
| `*T` (타입 자리) | "T 의 포인터" 타입 |

**① 함수가 내 변수를 채우거나 고치게 하려면 포인터를 넘깁니다.** Go 는 값을 복사해서 넘기기 때문입니다.

```go
var b opsv1.Backup
r.Get(ctx, req.NamespacedName, &b)   // &b 를 넘겨야 Get 이 b 를 채울 수 있음
r.Update(ctx, &b)                    // 서버 응답(새 resourceVersion)도 b 에 다시 써 줌
```

**② 쿠버네티스 타입은 "선택 필드"를 포인터로 표현합니다.** `nil` 이면 "값 없음(기본값 사용)", 값이 있으면 그 값입니다.

```go
// Deployment.Spec.Replicas 의 타입은 *int32
replicas := int32(3)
dep.Spec.Replicas = &replicas             // 리터럴 3 에는 & 를 못 붙이므로 변수를 거침

if dep.Spec.Replicas != nil {             // 읽을 때는 nil 확인 후 * 로 꺼냄
	fmt.Println(*dep.Spec.Replicas)
}

// 헬퍼를 쓰면 편함: k8s.io/utils/ptr
dep.Spec.Replicas = ptr.To(int32(3))
n := ptr.Deref(dep.Spec.Replicas, 1)      // nil 이면 1
```

**③ nil 포인터를 `*` 로 꺼내면 panic** 이 나고 컨트롤러가 죽습니다. 포인터 필드는 꼭 nil 확인을 하세요.

### 1.7 메서드와 리시버

```go
type BackupReconciler struct {
	client.Client                 // 임베딩: r.Get, r.Update, r.Create 를 바로 쓸 수 있음
	Scheme *runtime.Scheme
}

// (r *BackupReconciler) 가 리시버. "BackupReconciler 의 메서드" 라는 뜻
func (r *BackupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	...
}
```

- 리시버는 거의 항상 **포인터 리시버(`*T`)** 로 씁니다. 복사 비용이 없고 필드를 고칠 수 있습니다.
- `r.Get(...)` 은 임베딩한 `client.Client` 의 메서드입니다. `r.Client.Get(...)` 과 같습니다.

### 1.8 인터페이스

인터페이스는 "이 메서드들을 가진 타입이면 무엇이든"이라는 뜻입니다. **선언 없이 메서드만 맞으면 자동으로 만족**합니다.

```go
type Object interface {            // controller-runtime 의 client.Object (단순화)
	GetName() string
	GetNamespace() string
	// ...
}
```

- `*opsv1.Backup`, `*batchv1.CronJob`, `*corev1.Pod` 는 모두 `client.Object` 입니다. 그래서 `r.Get`, `r.Create`, `controllerutil.SetControllerReference` 같은 함수 하나가 모든 리소스를 받을 수 있습니다.
- 메서드가 **포인터 리시버로 정의**되어 있기 때문에 `Backup` 이 아니라 **`*Backup`(포인터)** 이 인터페이스를 만족합니다. `r.Create(ctx, b)` 가 아니라 `r.Create(ctx, &b)` 인 이유입니다.

타입 단언(assertion)은 가끔 나옵니다.

```go
if cj, ok := obj.(*batchv1.CronJob); ok {
	fmt.Println(cj.Spec.Schedule)
}
```

### 1.9 slice, map, range

```go
containers := []corev1.Container{          // slice (가변 길이 배열)
	{Name: "app", Image: "nginx"},
}
containers = append(containers, corev1.Container{Name: "sidecar", Image: "busybox"})
len(containers)

labels := map[string]string{"app": "backup"}   // map
labels["team"] = "ops"
v, ok := labels["env"]                        // 없으면 v = "", ok = false
delete(labels, "team")

for i, c := range containers {                // index, value
	fmt.Println(i, c.Name)
}
for k, v := range labels {
	fmt.Println(k, v)
}
```

- **nil map 에 쓰면 panic** 입니다. `obj.Labels` 가 nil 일 수 있으므로 먼저 만듭니다.
  ```go
  if obj.Labels == nil {
  	obj.Labels = map[string]string{}
  }
  obj.Labels["app"] = "backup"
  ```
- `range` 의 `c` 는 **복사본**입니다. slice 안의 원소를 고치려면 인덱스로 접근합니다: `containers[i].Image = "..."`.

### 1.10 클로저 (익명 함수)

함수를 값처럼 넘길 수 있고, 바깥 변수를 그대로 씁니다. `CreateOrUpdate` 의 "mutate 함수"가 이 형태입니다.

```go
schedule := "0 2 * * *"
mutate := func() error {
	cj.Spec.Schedule = schedule     // 바깥 변수 cj, schedule 을 사용
	return nil
}
_ = mutate()
```

### 1.11 context

`context.Context` 는 **취소 신호와 마감 시간을 함수 호출 사슬 전체에 전달**하는 값입니다. 규칙은 두 가지뿐입니다.

- 첫 번째 인자로 받고(`ctx context.Context`), 아래 호출에 **그대로 넘깁니다**: `r.Get(ctx, ...)`.
- 직접 만들 일은 거의 없습니다. 컨트롤러가 종료될 때 manager 가 ctx 를 취소해 줍니다.

### 1.12 defer

함수가 끝날 때 실행할 일을 예약합니다. 파일·응답 닫기에 씁니다.

```go
resp, err := http.Get(url)
if err != nil {
	return err
}
defer resp.Body.Close()
```

### 1.13 직접 돌려 보기 (1부 복습)

```go
package main

import (
	"errors"
	"fmt"
)

type Spec struct {
	Schedule  string
	Retention *int32
}

var ErrInvalid = errors.New("invalid spec")

func validate(s *Spec) error {
	if s.Schedule == "" {
		return fmt.Errorf("schedule is empty: %w", ErrInvalid)
	}
	if s.Retention != nil && *s.Retention < 1 {
		return fmt.Errorf("retention=%d: %w", *s.Retention, ErrInvalid)
	}
	return nil
}

func defaultRetention(s *Spec) {
	if s.Retention == nil {
		v := int32(7)
		s.Retention = &v
	}
}

func main() {
	specs := []Spec{
		{Schedule: "0 2 * * *"},
		{Schedule: ""},
	}
	for i := range specs {
		s := &specs[i]                       // 원소를 고치기 위해 포인터로
		defaultRetention(s)
		if err := validate(s); err != nil {
			fmt.Println("error:", err, "invalid?", errors.Is(err, ErrInvalid))
			continue
		}
		fmt.Printf("ok: %s retention=%d\n", s.Schedule, *s.Retention)
	}
}
```

예상 출력:

```
ok: 0 2 * * * retention=7
error: schedule is empty: invalid spec invalid? true
```

이 코드가 막힘없이 읽히면 2부로 넘어가도 됩니다.

---

## 2부. controller-runtime 으로 Reconcile 짜기

### 2.1 프로젝트 만들기

```bash
brew install kubebuilder      # 또는 https://book.kubebuilder.io/quick-start
mkdir backup-operator && cd backup-operator
kubebuilder init --domain example.com --repo example.com/backup-operator
kubebuilder create api --group ops --version v1 --kind Backup   # Resource/Controller 둘 다 y
```

| 파일 | 내가 고치는가 | 내용 |
|---|---|---|
| `api/v1/backup_types.go` | ✅ | Spec/Status 구조체 = CRD 스키마 |
| `internal/controller/backup_controller.go` | ✅ | `Reconcile` |
| `cmd/main.go` | 가끔 | manager 생성, 컨트롤러 등록 (생성된 그대로 둬도 됨) |
| `config/` | 생성됨 | CRD, RBAC, 배포 매니페스트 (`make manifests` 가 갱신) |
| `zz_generated.deepcopy.go` | ❌ | `make generate` 가 생성. 직접 고치지 않음 |

```bash
make generate manifests   # types.go 를 고친 뒤 항상 실행 (DeepCopy, CRD YAML, RBAC 생성)
make install              # CRD 를 현재 kubeconfig 클러스터에 설치
make run                  # 컨트롤러를 내 PC 에서 실행 (클러스터에 붙어서 동작)
```

로컬 연습용 클러스터는 `kind create cluster` 가 가장 간단합니다.

### 2.2 types.go – 마커(marker)로 CRD 를 만든다

`// +kubebuilder:...` 주석은 그냥 주석이 아니라 **`make manifests` 가 읽는 지시문**입니다.

```go
type BackupSpec struct {
	// cron 형식 스케줄
	// +kubebuilder:validation:MinLength=1
	Schedule string `json:"schedule"`              // omitempty 없음 → 필수

	// 남길 Job 개수
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=7
	// +optional
	Retention int32 `json:"retention,omitempty"`
}
```

| 마커 | 효과 |
|---|---|
| `+kubebuilder:object:root=true` | 이 struct 가 최상위 리소스 (Backup, BackupList 에 붙임) |
| `+kubebuilder:subresource:status` | `/status` 서브리소스. status 를 `Status().Update` 로만 고칠 수 있게 됨 |
| `+kubebuilder:validation:Minimum=1` 등 | CRD 스키마 검증 |
| `+kubebuilder:default=7` | 기본값 (API 서버가 채움) |
| `+optional` | 필수 아님 |
| `+kubebuilder:printcolumn:...` | `kubectl get` 컬럼 |
| `+kubebuilder:rbac:...` (컨트롤러 파일) | 컨트롤러에 필요한 RBAC Role 생성 |

### 2.3 Reconcile 의 사고방식

Reconcile 은 **"이벤트 처리기"가 아니라 "상태 맞추기 함수"** 입니다.

- 무엇이 바뀌었는지(생성/수정/삭제) **알려 주지 않습니다**. 이름(`req.NamespacedName`)만 줍니다.
- 그래서 매번 **현재 상태를 처음부터 읽고, 원하는 상태와 비교해서 맞춥니다.**
- 같은 입력으로 **여러 번 호출돼도 결과가 같아야 합니다**(멱등성). 재시작, 재시도, 주기적 재동기화 때문에 실제로 여러 번 호출됩니다.

```
Reconcile(name)
 ├─ 1. CR 읽기             없으면(삭제됨) → 종료
 ├─ 2. 삭제 중인가?         finalizer 로 외부 정리 → finalizer 제거 → 종료
 ├─ 3. 자식 리소스 맞추기    CreateOrUpdate (+ ownerReference)
 ├─ 4. status 기록         Status().Update
 └─ 5. 결과 반환           ctrl.Result{} / RequeueAfter / error
```

### 2.4 Reconcile 반환값

| 반환 | 의미 |
|---|---|
| `return ctrl.Result{}, nil` | 성공. 다음 이벤트가 올 때까지 대기 |
| `return ctrl.Result{RequeueAfter: time.Minute}, nil` | 성공. 1분 뒤 다시 호출 (외부 상태 폴링 등) |
| `return ctrl.Result{}, err` | 실패. **지수 백오프로 자동 재시도**하고 에러 로그를 남김 |

- 에러를 삼키고 `nil` 을 돌려주면 재시도가 안 됩니다. 처리할 수 없는 에러는 **그대로 반환**하세요.
- 사용자 입력이 잘못돼서 재시도해도 소용없는 경우에는 status condition 에 이유를 쓰고 `nil` 을 반환합니다.

### 2.5 client 사용법

```go
// 읽기 (캐시에서 읽음 – 빠르지만 방금 쓴 값이 바로 안 보일 수 있음)
var b opsv1.Backup
err := r.Get(ctx, req.NamespacedName, &b)

var list batchv1.CronJobList
err = r.List(ctx, &list, client.InNamespace(b.Namespace), client.MatchingLabels{"app": "backup"})

// 쓰기
err = r.Create(ctx, cj)
err = r.Update(ctx, &b)                 // spec, metadata(finalizer, label) 변경
err = r.Status().Update(ctx, &b)        // status 변경 (subresource:status 일 때)
err = r.Delete(ctx, cj)
```

에러 판별 (`apierrors "k8s.io/apimachinery/pkg/api/errors"`):

| 함수 | 상황 | 보통 처리 |
|---|---|---|
| `client.IgnoreNotFound(err)` | Get 했는데 이미 삭제됨 | `nil` 로 바꿔 정상 종료 |
| `apierrors.IsNotFound(err)` | 자식 리소스가 없음 | 새로 만듦 |
| `apierrors.IsAlreadyExists(err)` | Create 경합 | 무시하거나 다시 Get |
| `apierrors.IsConflict(err)` | 내가 읽은 뒤 누가 먼저 수정함 (resourceVersion 불일치) | 에러를 반환해 재시도. 다음 호출에서 최신 값을 다시 읽음 |

### 2.6 CreateOrUpdate – 자식 리소스 맞추기의 표준 패턴

```go
cj := &batchv1.CronJob{
	ObjectMeta: metav1.ObjectMeta{Name: b.Name + "-backup", Namespace: b.Namespace},
}
op, err := controllerutil.CreateOrUpdate(ctx, r.Client, cj, func() error {
	// 여기서 "원하는 상태"를 cj 에 써 넣는다 (있으면 기존 값 위에, 없으면 빈 객체 위에)
	cj.Spec.Schedule = b.Spec.Schedule
	return controllerutil.SetControllerReference(&b, cj, r.Scheme)
})
// op: "created" / "updated" / "unchanged"
```

동작 순서는 다음과 같습니다.
1. 이름으로 Get 합니다.
2. 없으면 mutate 함수를 실행한 뒤 Create 합니다.
3. 있으면 mutate 함수를 실행하고, 실행 전과 비교해 **달라졌을 때만** Update 합니다.

mutate 함수 안에서는 **내가 관리하는 필드만** 설정하세요. 객체를 통째로 새로 만들어 덮으면 API 서버가 채운 기본값(`imagePullPolicy`, `terminationMessagePath` 등)이 매번 지워집니다. 그러면 "변경됨"으로 판단되어 **Reconcile 할 때마다 Update 요청이 나갑니다.**

실측(3.4 테스트, envtest)에서 비교한 결과는 다음과 같습니다.

| mutate 방식 | 1회차 | 2회차 (spec 변화 없음) | resourceVersion |
|---|---|---|---|
| 필드만 설정 (3.2 코드) | `created` | `unchanged` (요청 없음) | 그대로 |
| `Containers` 를 통째로 새로 만듦 | `created` | **`updated`** (불필요한 요청) | 그대로 |

서버가 기본값을 다시 채운 결과가 같으면 no-op 이 되어 resourceVersion 은 바뀌지 않습니다. 그래서 **겉으로는 문제가 안 보입니다.** 하지만 Reconcile 마다 API 서버에 쓰기 요청이 가고, 웹훅과 감사 로그도 그만큼 늘어납니다. 확인하려면 `op` 값을 로그로 보세요(`go test -v` 로 실행하면 보입니다).

### 2.7 ownerReference – 부모가 지워지면 자식도 지워지게

`SetControllerReference(owner, child, scheme)` 는 자식의 `metadata.ownerReferences` 에 부모를 기록합니다. 효과는 두 가지입니다.

- **부모(Backup) 삭제 시 자식(CronJob) 자동 삭제** (쿠버네티스 GC)
- `SetupWithManager` 에서 `Owns(&batchv1.CronJob{})` 를 쓰면, **자식이 바뀌거나 지워질 때 부모의 Reconcile 이 호출**됩니다. 누가 CronJob 을 손으로 지워도 다시 만들어집니다.

제약: 부모와 자식은 **같은 namespace** 여야 합니다. namespaced 리소스가 cluster-scoped 리소스를 부모로 두는 것은 됩니다.

### 2.8 finalizer – 클러스터 밖 자원을 정리해야 할 때

ownerReference 는 클러스터 안의 리소스만 지워 줍니다. S3 버킷, DB 계정, 외부 DNS 레코드처럼 **밖에 만든 것**을 지우려면 finalizer 를 씁니다.

```go
const finalizerName = "ops.example.com/finalizer"

if !b.DeletionTimestamp.IsZero() {                       // 삭제 요청됨
	if controllerutil.ContainsFinalizer(&b, finalizerName) {
		if err := cleanupExternal(ctx, &b); err != nil {
			return ctrl.Result{}, err                      // 실패하면 재시도 (CR 은 계속 남아 있음)
		}
		controllerutil.RemoveFinalizer(&b, finalizerName)
		if err := r.Update(ctx, &b); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

if controllerutil.AddFinalizer(&b, finalizerName) {    // 없을 때만 추가하고 true 반환
	if err := r.Update(ctx, &b); err != nil {
		return ctrl.Result{}, err
	}
}
```

- finalizer 가 남아 있는 한 `kubectl delete` 를 해도 **CR 이 지워지지 않고** `DeletionTimestamp` 만 찍힙니다.
- 컨트롤러가 죽은 상태에서는 삭제가 영원히 멈춥니다. 정리 코드는 **실패해도 재시도 가능하게** 짜세요.
- 외부 자원이 없다면 finalizer 는 **쓰지 마세요.** ownerReference 만으로 충분합니다.

### 2.9 status 와 condition

```go
import "k8s.io/apimachinery/pkg/api/meta"

meta.SetStatusCondition(&b.Status.Conditions, metav1.Condition{
	Type:               "Ready",
	Status:             metav1.ConditionTrue,     // True / False / Unknown
	Reason:             "Reconciled",             // CamelCase, 기계가 읽는 값
	Message:            "CronJob is up to date",  // 사람이 읽는 값
	ObservedGeneration: b.Generation,
})
b.Status.ObservedGeneration = b.Generation
err := r.Status().Update(ctx, &b)
```

- `SetStatusCondition` 은 같은 Type 이 있으면 갱신하고 없으면 추가합니다. Status 값이 바뀔 때만 `LastTransitionTime` 을 갱신합니다.
- `ObservedGeneration` 을 기록해 두면, 사용자가 "내가 바꾼 spec 이 반영됐는지"를 `generation` 과 비교해서 알 수 있습니다.
- status 에는 **관찰한 사실만** 씁니다. 원하는 상태는 spec 에 있습니다.

### 2.10 로깅

```go
logger := log.FromContext(ctx)       // "sigs.k8s.io/controller-runtime/pkg/log"
logger.Info("cronjob reconciled", "name", cj.Name, "op", op)   // 메시지 + key, value 쌍
logger.Error(err, "failed to update status")
logger.V(1).Info("debug detail")     // 상세 로그 (--zap-log-level=debug 에서 보임)
```

- 로거에는 controller 이름과 CR 이름이 이미 들어 있습니다.
- 에러를 반환하면 controller-runtime 이 대신 로그를 남깁니다. **같은 에러를 두 번 찍지 마세요.**

### 2.11 SetupWithManager – 무엇을 watch 할지

```go
func (r *BackupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&opsv1.Backup{}).          // 이 CR 의 변경 → 이 CR 이름으로 Reconcile
		Owns(&batchv1.CronJob{}).      // 내가 owner 인 CronJob 의 변경 → owner 이름으로 Reconcile
		Named("backup").
		Complete(r)
}
```

- 줄 끝의 `.` 은 **메서드 체이닝**입니다. Go 에서는 줄바꿈 전에 `.` 을 둬야 합니다.
- `Owns` 로 watch 할 리소스는 `+kubebuilder:rbac` 에 `list;watch` 권한이 있어야 합니다. 없으면 시작할 때 캐시 동기화에서 멈춥니다.

---

## 3부. 전체 예제 – Backup CR 이 CronJob 을 만든다

### 3.1 `api/v1/backup_types.go`

Kubebuilder 가 만든 파일에서 Spec/Status 와 마커만 바꿉니다. `SchemeBuilder`, `SchemeGroupVersion` 은 같은 패키지의 `groupversion_info.go` 에 이미 있습니다. `init()` 과 태그(`omitzero`)는 **Kubebuilder 버전마다 생성 형태가 다르므로 생성된 그대로 두고** Spec/Status 만 고치세요(아래는 v4.16 생성 형태).

> `omitzero` 는 Go 1.24 에 추가된 태그로, struct 가 zero value 이면 JSON 에서 뺍니다. `omitempty` 는 struct 에는 효과가 없어서 최신 scaffold 는 `metadata`, `status` 에 `omitzero` 를 씁니다.

```go
package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// BackupSpec 은 사용자가 원하는 상태입니다.
type BackupSpec struct {
	// cron 형식 스케줄 (예: "0 2 * * *")
	// +kubebuilder:validation:MinLength=1
	Schedule string `json:"schedule"`

	// 남길 성공 Job 개수
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=7
	// +optional
	Retention int32 `json:"retention,omitempty"`
}

// BackupStatus 는 컨트롤러가 관찰한 상태입니다.
type BackupStatus struct {
	// +optional
	CronJobName string `json:"cronJobName,omitempty"`
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=bk
// +kubebuilder:printcolumn:name="Schedule",type=string,JSONPath=`.spec.schedule`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Backup 은 backups API 의 스키마입니다.
type Backup struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec BackupSpec `json:"spec"`
	// +optional
	Status BackupStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// BackupList 는 Backup 목록입니다.
type BackupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Backup `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Backup{}, &BackupList{})
		return nil
	})
}
```

### 3.2 `internal/controller/backup_controller.go`

```go
package controller

import (
	"context"
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	opsv1 "example.com/backup-operator/api/v1"
)

// BackupReconciler 는 Backup 을 CronJob 으로 맞춥니다.
type BackupReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=ops.example.com,resources=backups,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=ops.example.com,resources=backups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch;create;update;patch;delete

func (r *BackupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// 1. CR 읽기. 이미 지워졌으면 할 일 없음 (CronJob 은 ownerReference 로 GC 가 지움)
	var b opsv1.Backup
	if err := r.Get(ctx, req.NamespacedName, &b); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// 2. 삭제 중이면 아무것도 만들지 않음 (외부 자원이 없으므로 finalizer 불필요)
	if !b.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	// 3. 원하는 상태: "<이름>-backup" CronJob
	cj := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: b.Name + "-backup", Namespace: b.Namespace},
	}
	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, cj, func() error {
		retention := b.Spec.Retention
		cj.Spec.Schedule = b.Spec.Schedule
		cj.Spec.SuccessfulJobsHistoryLimit = &retention

		pod := &cj.Spec.JobTemplate.Spec.Template.Spec // 긴 경로는 포인터로 받아서 짧게
		pod.RestartPolicy = corev1.RestartPolicyOnFailure
		if len(pod.Containers) == 0 {
			pod.Containers = []corev1.Container{{Name: "backup"}}
		}
		pod.Containers[0].Image = "public.ecr.aws/docker/library/busybox:stable"
		pod.Containers[0].Command = []string{"sh", "-c", "echo backup at $(date)"}

		return controllerutil.SetControllerReference(&b, cj, r.Scheme)
	})
	if err != nil {
		setReady(&b, metav1.ConditionFalse, "CronJobFailed", err.Error())
		if serr := r.Status().Update(ctx, &b); serr != nil {
			logger.Error(serr, "failed to update status")
		}
		return ctrl.Result{}, fmt.Errorf("reconcile cronjob %s: %w", cj.Name, err)
	}
	if op != controllerutil.OperationResultNone {
		logger.Info("cronjob reconciled", "cronjob", cj.Name, "operation", op)
	}

	// 4. 관찰한 상태 기록
	b.Status.CronJobName = cj.Name
	b.Status.ObservedGeneration = b.Generation
	setReady(&b, metav1.ConditionTrue, "Reconciled", "CronJob is up to date")
	if err := r.Status().Update(ctx, &b); err != nil {
		return ctrl.Result{}, err // Conflict 포함: 재시도 때 최신 값을 다시 읽음
	}
	return ctrl.Result{}, nil
}

// setReady 는 Ready condition 을 설정합니다.
func setReady(b *opsv1.Backup, status metav1.ConditionStatus, reason, msg string) {
	meta.SetStatusCondition(&b.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             status,
		Reason:             reason,
		Message:            msg,
		ObservedGeneration: b.Generation,
	})
}

// SetupWithManager 는 watch 대상을 등록합니다.
func (r *BackupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&opsv1.Backup{}).
		Owns(&batchv1.CronJob{}).
		Named("backup").
		Complete(r)
}
```

포인트:
- mutate 함수 안에서 `Containers` 를 통째로 바꾸지 않고, **첫 컨테이너의 내가 관리하는 필드만** 설정합니다(2.6).
- `pod := &cj.Spec...` 는 긴 필드 경로를 **포인터로 받아서** 고친 것입니다. `pod := cj.Spec...` (복사본)로 받으면 cj 에 반영되지 않습니다.
- 상태 갱신 실패 시 재시도는 controller-runtime 에 맡깁니다.

### 3.3 실행과 확인

```bash
make generate manifests install
make run                                       # 터미널 1: 컨트롤러 로그 확인

# 터미널 2
cat <<'EOF' | kubectl apply -f -
apiVersion: ops.example.com/v1
kind: Backup
metadata: { name: daily-db }
spec: { schedule: "0 2 * * *" }
EOF

kubectl get bk                                 # Ready=True
kubectl get cronjob daily-db-backup -o yaml | grep -A5 ownerReferences
kubectl delete cronjob daily-db-backup         # 손으로 지워도
kubectl get cronjob                            # 다시 생김 (Owns 덕분)
kubectl patch bk daily-db --type=merge -p '{"spec":{"schedule":"*/5 * * * *"}}'
kubectl get cronjob daily-db-backup -o jsonpath='{.spec.schedule}'   # 반영됨
kubectl delete bk daily-db                     # CronJob 도 함께 삭제 (GC)
```

### 3.4 테스트

Kubebuilder 프로젝트에는 `envtest` 가 설정돼 있습니다. 실제 etcd 와 kube-apiserver 를 로컬에 띄워서 테스트합니다. 클러스터는 필요 없습니다.

```bash
make test
```

생성된 `internal/controller/backup_controller_test.go` 는 `schedule` 없이 CR 을 만들기 때문에, 이 스키마(`MinLength=1`)에서는 실패합니다. 아래처럼 바꿉니다. 이 문서를 검증할 때 실제로 통과한 테스트입니다. Reconcile 을 **직접 호출**해서 결과를 확인하므로, 컨트롤러를 띄울 필요가 없습니다.

```go
package controller

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	opsv1 "example.com/backup-operator/api/v1"
)

var _ = Describe("Backup Controller", func() {
	ctx := context.Background()
	key := types.NamespacedName{Name: "daily-db", Namespace: "default"}
	cjKey := types.NamespacedName{Name: "daily-db-backup", Namespace: "default"}

	It("schedule 이 비면 API 서버가 거부", func() {
		bad := &opsv1.Backup{ObjectMeta: metav1.ObjectMeta{Name: "bad", Namespace: "default"}}
		Expect(k8sClient.Create(ctx, bad)).NotTo(Succeed())
	})

	It("CronJob 생성, 기본값, ownerRef, status, 멱등성, spec 변경 반영", func() {
		b := &opsv1.Backup{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
			Spec:       opsv1.BackupSpec{Schedule: "0 2 * * *"},
		}
		Expect(k8sClient.Create(ctx, b)).To(Succeed())
		Expect(b.Spec.Retention).To(Equal(int32(7)), "default=7 마커")

		r := &BackupReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())

		var cj batchv1.CronJob
		Expect(k8sClient.Get(ctx, cjKey, &cj)).To(Succeed())
		Expect(cj.Spec.Schedule).To(Equal("0 2 * * *"))
		Expect(*cj.Spec.SuccessfulJobsHistoryLimit).To(Equal(int32(7)))
		Expect(cj.OwnerReferences).To(HaveLen(1))

		Expect(k8sClient.Get(ctx, key, b)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(b.Status.Conditions, "Ready")).To(BeTrue())

		// 멱등성: 다시 호출해도 CronJob 이 바뀌지 않아야 함
		rv := cj.ResourceVersion
		_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, cjKey, &cj)).To(Succeed())
		Expect(cj.ResourceVersion).To(Equal(rv), "불필요한 Update 가 없어야 함")

		// spec 변경 반영
		b.Spec.Schedule = "*/5 * * * *"
		Expect(k8sClient.Update(ctx, b)).To(Succeed())
		_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, cjKey, &cj)).To(Succeed())
		Expect(cj.Spec.Schedule).To(Equal("*/5 * * * *"))

		// CR 삭제 후 Reconcile: NotFound 를 무시하고 정상 종료
		Expect(k8sClient.Delete(ctx, b)).To(Succeed())
		_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})
})
```

- `ResourceVersion` 이 그대로인지 비교하면 **멱등성**(2.3), 즉 같은 입력으로 다시 호출해도 결과가 바뀌지 않는지 확인할 수 있습니다.
- 단, 이 검사로는 "불필요한 Update 요청"까지는 잡히지 않습니다(2.6 표). 그건 `go test -v ./internal/controller/` 로 실행해서 2회차에 `cronjob reconciled ... "operation": "updated"` 로그가 **없는지** 보면 됩니다.
- `k8sClient`, `ctx` 는 생성된 `suite_test.go` 가 준비해 줍니다.

> envtest 에는 kube-controller-manager 가 없습니다. 그래서 GC(ownerReference 로 자식 삭제)가 **동작하지 않습니다.** 삭제 연쇄는 kind 같은 실제 클러스터에서 확인하세요.

---

## 4부. 자주 하는 실수

| 실수 | 증상 | 고치기 |
|---|---|---|
| `r.Get(ctx, key, b)` 처럼 `&` 를 빠뜨림 | 컴파일 에러: `Backup does not implement ... Object (method DeepCopyObject has pointer receiver)` (1.8 참고) | `&b` |
| 포인터 필드를 nil 확인 없이 `*` 로 꺼냄 | panic, 컨트롤러 재시작 | `if p != nil` 또는 `ptr.Deref` |
| nil map 에 대입 | panic | 먼저 `map[string]string{}` 생성 |
| status 를 `r.Update` 로 고침 | status 가 저장 안 됨 (subresource 가 무시) | `r.Status().Update` |
| 에러를 로그만 찍고 `nil` 반환 | 재시도 안 되고 상태가 영원히 어긋남 | `return ctrl.Result{}, err` |
| mutate 함수에서 자식 spec 을 통째로 새로 만듦 | 매 Reconcile 마다 Update 요청 (resourceVersion 은 그대로라 잘 안 보임) | 관리하는 필드만 설정 (2.6) |
| 불변 필드가 있는 리소스(TrainJob, Job 의 template 등)를 CreateOrUpdate 로 맞춤 | `field is immutable` 에러로 Reconcile 이 계속 실패 | "없으면 만들고, 있으면 상태만 읽기" ([TrainJob 예제](examples/trainjob-operator/)) |
| "생성 이벤트일 때만 만든다" 식의 분기 | 재시작 후 놓친 변경을 못 맞춤 | 항상 현재 상태를 읽고 원하는 상태로 맞춤 |
| 자식 이름에 랜덤 값을 씀 | Reconcile 할 때마다 새 리소스 생성 | 부모 이름에서 **결정적으로** 만든 이름 |
| RBAC 마커 누락 | `forbidden` 에러, 또는 시작 시 캐시 동기화 대기 | 마커 추가 후 `make manifests` |
| types.go 수정 후 generate 를 안 함 | DeepCopy 컴파일 에러, CRD 에 필드 없음 | `make generate manifests install` |
| Get 직후 방금 만든 객체가 안 보임 | 캐시 지연으로 중복 Create → AlreadyExists | CreateOrUpdate 사용, AlreadyExists 는 재시도에 맡김 |

## 연습 과제

1. `Spec` 에 `Suspend bool` 을 추가하고, 그 값을 `cj.Spec.Suspend`(`*bool`)에 반영하세요. (포인터 필드 다루기)
2. CronJob 에 `app.kubernetes.io/managed-by: backup-operator` 라벨을 붙이세요. 사용자가 단 다른 라벨은 지우지 마세요. (nil map, map 병합)
3. `schedule` 이 cron 형식이 아니면 CronJob 을 만들지 말고 `Ready=False, Reason=InvalidSchedule` 을 기록한 뒤, **재시도하지 않게** 하세요. (`github.com/robfig/cron/v3` 의 `cron.ParseStandard`)
4. 외부 시스템에 "백업 등록"을 한다고 가정하고(로그 출력으로 대체) finalizer 를 추가하세요. CR 을 지울 때 "등록 해제" 로그가 찍혀야 합니다. (2.8)
5. `Status` 에 최근 성공한 Job 의 시간을 기록하세요. Job 목록은 `r.List` 로 읽고, Job 의 owner 는 CronJob 입니다. (List, 정렬)

## 참고

- [A Tour of Go](https://go.dev/tour/) – 1부 내용을 브라우저에서 직접 실행
- [Effective Go](https://go.dev/doc/effective_go)
- [The Kubebuilder Book – CronJob 튜토리얼](https://book.kubebuilder.io/cronjob-tutorial/cronjob-tutorial) – 이 문서와 같은 주제를 더 길게 다룸
- [controller-runtime GoDoc](https://pkg.go.dev/sigs.k8s.io/controller-runtime)
- [Kubernetes API Conventions – status, conditions](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md)
