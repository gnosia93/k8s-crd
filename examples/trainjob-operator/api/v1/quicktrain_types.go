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

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// QuickTrainSpec 은 "이 이미지로 이 명령을 N 노드에서 학습시켜 줘" 입니다.
type QuickTrainSpec struct {
	// 학습 컨테이너 이미지
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`

	// 실행할 명령 (예: ["python", "train.py"])
	// +optional
	Command []string `json:"command,omitempty"`

	// 노드(Pod) 수
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=1
	// +optional
	NumNodes int32 `json:"numNodes,omitempty"`

	// 사용할 ClusterTrainingRuntime 이름
	// +kubebuilder:default="torch-distributed"
	// +optional
	Runtime string `json:"runtime,omitempty"`
}

// QuickTrainStatus 는 컨트롤러가 관찰한 상태입니다.
type QuickTrainStatus struct {
	// 생성한 TrainJob 이름
	// +optional
	TrainJobName string `json:"trainJobName,omitempty"`

	// Created / Running / Succeeded / Failed
	// +optional
	Phase string `json:"phase,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=qt
// +kubebuilder:printcolumn:name="TrainJob",type=string,JSONPath=`.status.trainJobName`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// QuickTrain 은 Kubeflow TrainJob 을 간단하게 만들어 주는 CR 입니다.
type QuickTrain struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec QuickTrainSpec `json:"spec"`
	// +optional
	Status QuickTrainStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// QuickTrainList 는 QuickTrain 목록입니다.
type QuickTrainList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []QuickTrain `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &QuickTrain{}, &QuickTrainList{})
		return nil
	})
}
