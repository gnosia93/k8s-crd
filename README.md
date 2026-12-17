# Kubernetes CRD 만들기 – 간단 정리

CRD(CustomResourceDefinition)는 **새 리소스 종류를 API 서버에 등록하는 것**입니다. 등록하면 `kubectl get <내리소스>` 처럼 기본 리소스와 똑같이 쓸 수 있습니다.

단, CRD 만으로는 **데이터가 저장될 뿐**입니다. CR 을 만들어도 아무 일도 일어나지 않고, 실제 동작은 그 CR 을 watch 하는 **컨트롤러**가 만듭니다.

```
CRD (스키마 등록)  →  CR (원하는 상태 기록)  →  컨트롤러 (실제 상태를 맞춤, status 기록)
```

## 목차

| 문서 | 내용 |
|---|---|
| 이 README | CRD 정의, CR 생성, 컨트롤러를 직접 짜야 하는지 |
| [`go-for-reconcile.md`](go-for-reconcile.md) | **Reconcile 을 짜기 위한 Go 매뉴얼**: Go 기초 → controller-runtime → 전체 예제(Backup → CronJob) + envtest 테스트 |
| [`examples/trainjob-operator/`](examples/trainjob-operator/) | **Kubeflow TrainJob 을 만드는 아주 간단한 컨트롤러** (Kubebuilder 프로젝트, `make test` 로 바로 실행) |

## 1. CRD 정의

[`manifests/crd.yaml`](manifests/crd.yaml)

```yaml
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: backups.example.com          # 반드시 <plural>.<group>
spec:
  group: example.com
  scope: Namespaced                   # 또는 Cluster
  names:
    kind: Backup
    plural: backups
    singular: backup
    shortNames: [bk]
  versions:
    - name: v1
      served: true                    # API 로 제공
      storage: true                   # etcd 저장 버전 (하나만 true)
      schema:
        openAPIV3Schema:              # v1 CRD 는 스키마 필수
          type: object
          properties:
            spec:
              type: object
              required: [schedule]
              properties:
                schedule: { type: string }
                retention: { type: integer, minimum: 1, default: 7 }
            status:
              type: object
              properties:
                lastRun: { type: string }
      subresources:
        status: {}                    # status 를 spec 과 분리해 갱신
      additionalPrinterColumns:       # kubectl get 출력 컬럼
        - { name: Schedule, type: string, jsonPath: .spec.schedule }
        - { name: Age, type: date, jsonPath: .metadata.creationTimestamp }
```

```bash
kubectl apply -f manifests/crd.yaml
kubectl get crd backups.example.com
kubectl api-resources | grep backups
```

## 2. 커스텀 리소스(CR) 만들기

[`manifests/my-backup.yaml`](manifests/my-backup.yaml)

```yaml
apiVersion: example.com/v1
kind: Backup
metadata:
  name: daily-db
spec:
  schedule: "0 2 * * *"
```

```bash
kubectl apply -f manifests/my-backup.yaml
kubectl get bk                        # shortName 사용
kubectl explain backup.spec           # 스키마 기반 설명
```

- 스키마에 맞지 않으면 API 서버가 거부합니다. 예: `schedule` 이 빠지면 `spec.schedule: Required value`
- `retention` 은 넣지 않아도 기본값 `7` 이 들어갑니다.

## 3. 컨트롤러는 직접 짜야 하나?

기본적으로는 **그렇습니다.** 다만 항상 처음부터 짤 필요는 없습니다.

| 상황 | 방법 |
|---|---|
| 이미 누가 만든 기능이 필요함 (DB, 인증서, 백업 등) | **기존 오퍼레이터 설치**. CRD 와 컨트롤러가 같이 들어옵니다. 예: cert-manager, CloudNativePG, Velero |
| 기존 리소스 몇 개를 묶어 찍어내는 정도 | 코드 없이 **Crossplane Composition**, **KRO**, **Metacontroller** 로 "CR → Deployment/Service 생성" 규칙만 선언 |
| 설정값 저장 용도로만 씀 | 컨트롤러 없이 CRD 만 둠. 다른 앱이 읽어 가기만 하면 됨 |
| 고유한 비즈니스 로직이 있음 | **직접 작성**: Kubebuilder / Operator SDK (Go), kopf (Python) |

> 권장 순서: 먼저 **이미 있는 오퍼레이터로 되는지** 찾아보고, 없을 때 직접 짭니다.

### 직접 짤 때: Reconcile 함수 하나가 핵심

"CR 의 spec(원하는 상태)과 현재 상태를 비교해서 맞추고, 결과를 status 에 쓴다"를 반복하면 됩니다. watch, 재시도, 리더 선출, RBAC 같은 나머지 뼈대는 Kubebuilder 가 만들어 줍니다.

```bash
kubebuilder init --domain example.com --repo example.com/backup-operator
kubebuilder create api --group ops --version v1 --kind Backup
# api/v1/backup_types.go 의 Go 구조체를 수정하면 make manifests 가 CRD 스키마를 생성
make manifests install run
```

```go
func (r *BackupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    var b opsv1.Backup
    if err := r.Get(ctx, req.NamespacedName, &b); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }
    // spec.schedule 에 맞는 CronJob 이 있는지 확인 → 없으면 생성, 다르면 수정
    // ...
    b.Status.LastRun = time.Now().Format(time.RFC3339)
    return ctrl.Result{}, r.Status().Update(ctx, &b)
}
```

> 참고: Kubebuilder 로 만들면 group 이 `ops.example.com` 이 되므로, 위 1·2 의 수동 예시(`example.com`)와는 다른 CRD 가 됩니다.

## 주의할 점

- `metadata.name` 은 반드시 `<plural>.<group>` 형식이어야 합니다.
- `storage: true` 인 버전은 **하나만** 둘 수 있습니다.
- 스키마에 정의하지 않은 필드는 기본적으로 **지워집니다**(pruning). 자유 형식 필드가 필요하면 `x-kubernetes-preserve-unknown-fields: true` 를 넣으세요.
- CRD 를 삭제하면 **그 종류의 CR 이 전부 함께 삭제**됩니다.
- 컨트롤러에 검증·변환 **웹훅**이 있으면, 컨트롤 플레인이 그 Pod 에 접근할 수 있어야 합니다. EKS Hybrid Nodes 에서 온프렘 Pod CIDR 이 라우팅되지 않는다면 컨트롤러를 클라우드 노드에 띄우세요([AWS 문서](https://docs.aws.amazon.com/eks/latest/userguide/hybrid-nodes-webhooks.html)).

## 참고

- [Kubernetes – Extend the Kubernetes API with CustomResourceDefinitions](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/)
- [The Kubebuilder Book](https://book.kubebuilder.io/)
- [Operator SDK](https://sdk.operatorframework.io/)
- [kopf (Kubernetes Operator Pythonic Framework)](https://kopf.readthedocs.io/)
