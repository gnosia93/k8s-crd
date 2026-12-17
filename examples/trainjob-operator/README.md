# trainjob-operator – Kubeflow TrainJob 을 만드는 아주 간단한 컨트롤러

`QuickTrain` CR 하나를 만들면 컨트롤러가 **Kubeflow Trainer v2 의 `TrainJob`** 을 만들고, TrainJob 의 결과(Complete/Failed)를 `QuickTrain.status.phase` 로 옮겨 적습니다.

```
QuickTrain (ml.example.com/v1)  ──만듦──▶  TrainJob (trainer.kubeflow.org/v1alpha1)  ──▶ Kubeflow 가 Pod 실행
      ▲                                         │
      └──────── status.phase 반영 ◀──────────────┘ (Owns 로 watch)
```

[`../../go-for-reconcile.md`](../../go-for-reconcile.md) 의 Backup 예제와 구조는 같습니다. 차이점은 하나입니다.

> **TrainJob 의 `runtimeRef`, `trainer` 는 불변 필드입니다.** 그래서 CronJob 처럼 `CreateOrUpdate` 로 계속 맞출 수 없고, **"없으면 한 번 만들고, 이후에는 상태만 읽는다"** 패턴을 씁니다. QuickTrain 의 spec 을 바꿔도 이미 만든 TrainJob 에는 반영되지 않습니다. 다시 돌리려면 QuickTrain 을 지우고 새로 만드세요.

## 핵심 파일

| 파일 | 내용 |
|---|---|
| [`api/v1/quicktrain_types.go`](api/v1/quicktrain_types.go) | `QuickTrain` 스키마 (image, command, numNodes, runtime) |
| [`internal/controller/quicktrain_controller.go`](internal/controller/quicktrain_controller.go) | Reconcile: TrainJob 생성 → condition 을 보고 phase 결정 |
| [`cmd/main.go`](cmd/main.go) | `trainerv1alpha1.AddToScheme` 추가 (이 한 줄이 없으면 TrainJob 타입을 모름) |
| [`internal/controller/quicktrain_controller_test.go`](internal/controller/quicktrain_controller_test.go) | envtest 테스트 |
| [`test/crds/`](test/crds/) | envtest 용 Kubeflow TrainJob CRD (v2.4.0 에서 복사) |
| [`config/samples/ml_v1_quicktrain.yaml`](config/samples/ml_v1_quicktrain.yaml) | 샘플 CR |

Kubeflow 타입은 직접 정의하지 않고 Kubeflow 의 Go 모듈을 그대로 씁니다.

```bash
go get github.com/kubeflow/trainer/v2@v2.4.0
```

```go
import trainerv1alpha1 "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
```

## 테스트 (클러스터 불필요)

```bash
make test
```

envtest 는 kube-apiserver 만 띄우므로 Kubeflow 컨트롤러가 없습니다. 테스트는 TrainJob 의 status 를 직접 `Complete` 로 바꿔서 Kubeflow 의 동작을 흉내 냅니다. 확인하는 항목은 다음과 같습니다.

- TrainJob 생성, Kubeflow CRD 기본값(`runtimeRef.kind=ClusterTrainingRuntime`), ownerReference
- 두 번째 Reconcile 에서 TrainJob 을 다시 만들거나 고치지 않음
- TrainJob 의 `trainer` 를 바꾸면 API 서버가 거부 (불변 필드)
- TrainJob 이 `Complete` 가 되면 QuickTrain 이 `Succeeded`

## 실제 클러스터에서 실행

전제: Kubeflow Trainer v2 와 `torch-distributed` ClusterTrainingRuntime 이 설치된 클러스터.

```bash
# Kubeflow Trainer 설치 (버전은 https://github.com/kubeflow/trainer 릴리스 확인)
kubectl apply --server-side -k "https://github.com/kubeflow/trainer.git/manifests/overlays/manager?ref=v2.4.0"
kubectl apply --server-side -k "https://github.com/kubeflow/trainer.git/manifests/overlays/runtimes?ref=v2.4.0"
kubectl get clustertrainingruntimes

make install                 # QuickTrain CRD 설치
make run                     # 컨트롤러를 로컬에서 실행

# 다른 터미널
kubectl apply -f config/samples/ml_v1_quicktrain.yaml
kubectl get qt -w            # Created → Running → Succeeded
kubectl get trainjob hello-torch
kubectl logs -l jobset.sigs.k8s.io/jobset-name=hello-torch --tail=20
kubectl delete qt hello-torch   # TrainJob 도 함께 삭제 (ownerReference)
```

## 버전

Kubebuilder v4.16, controller-runtime v0.25, Kubeflow Trainer v2.4.0, Go 1.27 에서 `make build`, `make test` 를 통과했습니다. 실제 클러스터에서 Kubeflow 와 함께 실행해 보지는 않았습니다.
