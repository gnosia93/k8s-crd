/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"

	trainerv1alpha1 "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	mlv1 "example.com/trainjob-operator/api/v1"
)

// QuickTrainReconciler 는 QuickTrain 마다 TrainJob 을 하나 만들고, 그 결과를 status 로 옮깁니다.
type QuickTrainReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=ml.example.com,resources=quicktrains,verbs=get;list;watch
// +kubebuilder:rbac:groups=ml.example.com,resources=quicktrains/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=trainer.kubeflow.org,resources=trainjobs,verbs=get;list;watch;create

func (r *QuickTrainReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := logf.FromContext(ctx)

	// 1. CR 읽기
	var qt mlv1.QuickTrain
	if err := r.Get(ctx, req.NamespacedName, &qt); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !qt.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil // TrainJob 은 ownerReference 로 함께 삭제됨
	}

	// 2. TrainJob 이 있는지 확인. 없으면 "한 번만" 만든다.
	//    TrainJob 의 runtimeRef/trainer 는 불변 필드라서 CreateOrUpdate 로 계속 맞출 수 없다.
	var tj trainerv1alpha1.TrainJob
	err := r.Get(ctx, client.ObjectKey{Namespace: qt.Namespace, Name: qt.Name}, &tj)
	if apierrors.IsNotFound(err) {
		newTJ := buildTrainJob(&qt)
		if err := controllerutil.SetControllerReference(&qt, newTJ, r.Scheme); err != nil {
			return ctrl.Result{}, err
		}
		if err := r.Create(ctx, newTJ); err != nil {
			return ctrl.Result{}, fmt.Errorf("create trainjob: %w", err)
		}
		logger.Info("trainjob created", "trainjob", newTJ.Name)
		return ctrl.Result{}, r.setStatus(ctx, &qt, newTJ.Name, "Created")
	}
	if err != nil {
		return ctrl.Result{}, err
	}

	// 3. TrainJob 의 condition 을 보고 phase 를 정한다.
	phase := "Running"
	switch {
	case meta.IsStatusConditionTrue(tj.Status.Conditions, trainerv1alpha1.TrainJobComplete):
		phase = "Succeeded"
	case meta.IsStatusConditionTrue(tj.Status.Conditions, trainerv1alpha1.TrainJobFailed):
		phase = "Failed"
	}
	return ctrl.Result{}, r.setStatus(ctx, &qt, tj.Name, phase)
}

// buildTrainJob 은 QuickTrain 의 spec 으로 TrainJob 을 만든다.
func buildTrainJob(qt *mlv1.QuickTrain) *trainerv1alpha1.TrainJob {
	image := qt.Spec.Image
	numNodes := qt.Spec.NumNodes
	return &trainerv1alpha1.TrainJob{
		ObjectMeta: metav1.ObjectMeta{Name: qt.Name, Namespace: qt.Namespace},
		Spec: trainerv1alpha1.TrainJobSpec{
			RuntimeRef: trainerv1alpha1.RuntimeRef{Name: qt.Spec.Runtime},
			Trainer: &trainerv1alpha1.Trainer{
				Image:    &image,
				Command:  qt.Spec.Command,
				NumNodes: &numNodes,
			},
		},
	}
}

// setStatus 는 값이 바뀌었을 때만 status 를 갱신한다 (불필요한 API 호출 방지).
func (r *QuickTrainReconciler) setStatus(ctx context.Context, qt *mlv1.QuickTrain, tjName, phase string) error {
	if qt.Status.TrainJobName == tjName && qt.Status.Phase == phase {
		return nil
	}
	qt.Status.TrainJobName = tjName
	qt.Status.Phase = phase
	return r.Status().Update(ctx, qt)
}

// SetupWithManager 는 QuickTrain 과, 내가 만든 TrainJob 의 변화를 watch 한다.
func (r *QuickTrainReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&mlv1.QuickTrain{}).
		Owns(&trainerv1alpha1.TrainJob{}).
		Named("quicktrain").
		Complete(r)
}
