package controller

import (
	"context"

	trainerv1alpha1 "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	mlv1 "example.com/trainjob-operator/api/v1"
)

var _ = Describe("QuickTrain Controller", func() {
	ctx := context.Background()
	key := types.NamespacedName{Name: "mnist", Namespace: "default"}

	It("TrainJob 생성 → 상태 반영 (Running → Succeeded)", func() {
		qt := &mlv1.QuickTrain{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
			Spec: mlv1.QuickTrainSpec{
				Image:   "pytorch/pytorch:2.5.1-cuda12.4-cudnn9-runtime",
				Command: []string{"python", "-c", "print('hello trainjob')"},
			},
		}
		Expect(k8sClient.Create(ctx, qt)).To(Succeed())
		Expect(qt.Spec.NumNodes).To(Equal(int32(1)))
		Expect(qt.Spec.Runtime).To(Equal("torch-distributed"))

		r := &QuickTrainReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		reconcileOnce := func() {
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
		}

		// 1회차: TrainJob 생성
		reconcileOnce()
		var tj trainerv1alpha1.TrainJob
		Expect(k8sClient.Get(ctx, key, &tj)).To(Succeed())
		Expect(tj.Spec.RuntimeRef.Name).To(Equal("torch-distributed"))
		Expect(*tj.Spec.RuntimeRef.Kind).To(Equal("ClusterTrainingRuntime"), "Kubeflow CRD 기본값")
		Expect(*tj.Spec.Trainer.Image).To(Equal(qt.Spec.Image))
		Expect(*tj.Spec.Trainer.NumNodes).To(Equal(int32(1)))
		Expect(tj.OwnerReferences).To(HaveLen(1))
		Expect(k8sClient.Get(ctx, key, qt)).To(Succeed())
		Expect(qt.Status.Phase).To(Equal("Created"))

		// 2회차: TrainJob 이 이미 있음 → 다시 만들지 않고 Running
		rv := tj.ResourceVersion
		reconcileOnce()
		Expect(k8sClient.Get(ctx, key, &tj)).To(Succeed())
		Expect(tj.ResourceVersion).To(Equal(rv), "TrainJob 을 건드리지 않아야 함")
		Expect(k8sClient.Get(ctx, key, qt)).To(Succeed())
		Expect(qt.Status.Phase).To(Equal("Running"))

		// TrainJob 불변 필드 확인: trainer 를 바꾸면 API 서버가 거부
		changed := tj.DeepCopy()
		img := "other:latest"
		changed.Spec.Trainer.Image = &img
		err := k8sClient.Update(ctx, changed)
		Expect(err).To(HaveOccurred())
		GinkgoWriter.Println("immutable:", err)

		// Kubeflow 컨트롤러가 하는 일을 흉내: TrainJob 을 Complete 로
		meta.SetStatusCondition(&tj.Status.Conditions, metav1.Condition{
			Type: trainerv1alpha1.TrainJobComplete, Status: metav1.ConditionTrue,
			Reason: "JobsCompleted", Message: "done",
		})
		Expect(k8sClient.Status().Update(ctx, &tj)).To(Succeed())
		reconcileOnce()
		Expect(k8sClient.Get(ctx, key, qt)).To(Succeed())
		Expect(qt.Status.Phase).To(Equal("Succeeded"))
		Expect(qt.Status.TrainJobName).To(Equal("mnist"))
	})
})
